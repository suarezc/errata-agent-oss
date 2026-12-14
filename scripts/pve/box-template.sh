#!/bin/sh
# Rebuild the errata box template (VM 9200) with python3, poppler-utils,
# headless Chromium, fonts for Latin, CJK and emoji, and the boot script below.
# Run as root on the Proxmox host. Safe to rerun: each step checks what is
# already there.
#
# How it works: 9200 is full-cloned to a build VM (9299) that has no VM
# firewall, so it reaches the Debian mirrors. Packages go in through the guest
# agent. The build VM is cleaned, stopped, full-cloned back to 9200 and made a
# template, and then destroyed. Boxes get their firewall from the server at
# mint, so the template carries none.
#
# 9200 can be replaced only when no linked clone uses its disk. The script
# stops before touching 9200 if one does, and names it (docs/RUNBOOK.md).
#
# Override with env: TEMPLATE_ID, BUILD_ID, STORAGE, FORCE=1 (rebuild a
# template that already has this revision), and:
#   BRIDGE       the build VM's and the template's bridge, which has DHCP (vmbr0)
#   SERVER       required. The server's address on BRIDGE, such as 192.0.2.20
#   NET_GATEWAY  the box network's gateway, ERRATA_BOX_NET_GATEWAY (10.99.0.1)
#   NET_SERVER   the server's address on the box network, ERRATA_BOX_NET_SERVER
#                (10.99.0.2)
set -eu

TEMPLATE_ID="${TEMPLATE_ID:-9200}"
BUILD_ID="${BUILD_ID:-9299}"
STORAGE="${STORAGE:-local-zfs}"
BRIDGE="${BRIDGE:-vmbr0}"
SERVER="${SERVER:?set SERVER to the server's address}"
NET_GATEWAY="${NET_GATEWAY:-10.99.0.1}"
NET_SERVER="${NET_SERVER:-10.99.0.2}"
BUILD_NAME=errata-box-build
REVISION=errata-template-rev4
PACKAGES="python3 poppler-utils chromium fontconfig fonts-dejavu-core fonts-liberation2 fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji"

say() { printf '%s\n' "box-template: $*"; }
die() { say "stopped: $*"; exit 1; }

[ "$(id -u)" = 0 ] || die "run this as root on the Proxmox host"
command -v qm >/dev/null || die "qm is not here; this is not a Proxmox host"

exists() { qm config "$1" >/dev/null 2>&1; }
is_template() { qm config "$1" 2>/dev/null | grep -q '^template: 1'; }
vm_name() { qm config "$1" 2>/dev/null | sed -n 's/^name: //p'; }

# boot_script prints /usr/local/sbin/errata-box-ready: internal/boxes/ready.sh
# with the addresses above filled in. A test holds boot_template to that file.
boot_script() {
	boot_template | sed "s|^ready='http://[^:/]*|ready='http://$SERVER|
s|^bridge='http://[^:/]*|bridge='http://$SERVER|
s|^net_gateway=.*|net_gateway='$NET_GATEWAY'|
s|^net_server=.*|net_server='$NET_SERVER'|"
}
boot_template() {
	cat <<'READY'
#!/bin/sh
# errata-box-ready: announce this box to its server, save the exec token in the
# answer, fetch the errata binary and run it as the exec server. The boot unit
# runs it after cloud-init has set the hostname, errata-box-<vmid>-<nonce>,
# which is the box's only credential (docs/BOX.md §11).
set -eu

ready='http://192.168.1.43:3839/boxes/ready'
bridge='http://192.168.1.43:3839/boxes/bridge'
net_gateway='10.99.0.1'
net_server='10.99.0.2'
token_file=/run/errata-box.token
binary=/usr/local/bin/errata
name=$(hostname)

# A box on the box network has the default gateway that the server wrote to
# its cloud-init ipconfig0 at clone. Its server is at net_server there.
gateway=$(ip -4 route show default 2>/dev/null | awk '{print $3; exit}')
if [ "$gateway" = "$net_gateway" ]; then
	ready=$(printf '%s' "$ready" | sed "s|//[^:/]*|//$net_server|")
	bridge=$(printf '%s' "$bridge" | sed "s|//[^:/]*|//$net_server|")
fi

# A prompt gate box is named errata-gate-<port>-<vmid>-<nonce>. Its server is
# the gate lane on the same host at <port> (scripts/trial-gate.sh).
case "$name" in
errata-gate-[0-9]*-[0-9]*-*)
	port=${name#errata-gate-}
	port=${port%%-*}
	ready=$(printf '%s' "$ready" | sed "s|:[0-9]*/boxes/|:$port/boxes/|")
	bridge=$(printf '%s' "$bridge" | sed "s|:[0-9]*/boxes/|:$port/boxes/|")
	;;
esac

# /run is tmpfs: a restart of the service keeps the token and a boot loses it.
# After a boot the server answers with a token only while it is starting this
# box itself (docs/BOX.md §15). Otherwise the script exits and systemd retries.
if [ ! -s "$token_file" ]; then
	address=$(hostname -I 2>/dev/null | awk '{print $1}')
	answer=''
	n=0
	while [ "$n" -lt 30 ]; do
		answer=$(curl -fsS --max-time 5 -X POST "$ready" \
			-H 'Content-Type: application/json' \
			-d "{\"name\":\"$name\",\"address\":\"$address\"}") && break
		answer=''
		n=$((n + 1))
		sleep 2
	done
	[ -n "$answer" ] || exit 1
	token=$(printf '%s' "$answer" | sed -n 's/.*"exec_token":"\([0-9a-f]*\)".*/\1/p')
	[ -n "$token" ] || exit 1
	(umask 077; printf '%s' "$token" >"$token_file")
fi

# The binary is fetched rather than baked into the template, so a box runs the
# build its server runs.
if [ ! -x "$binary" ]; then
	curl -fsS --max-time 60 -o "$binary.new" "$bridge"
	chmod 0755 "$binary.new"
	mv "$binary.new" "$binary"
fi

mkdir -p /work
exec "$binary" exec-server --port 8080 --token-file "$token_file"
READY
}

# guest runs one shell command in the build VM through the guest agent and
# fails when the command exits non-zero.
guest() {
	out=$(qm guest exec "$BUILD_ID" --timeout 1800 -- bash -c "$1" 2>&1) || {
		printf '%s\n' "$out"
		die "the guest agent could not run: $1"
	}
	printf '%s\n' "$out" | sed -n 's/.*"out-data" *: *"\(.*\)".*/\1/p' | sed 's/\\n/\n/g' | tail -n 20
	printf '%s\n' "$out" | grep -q '"exitcode" *: *0' || {
		printf '%s\n' "$out"
		die "this command failed in the build VM: $1"
	}
}

# 1. Is there anything to do?
if exists "$TEMPLATE_ID" && [ "${FORCE:-0}" != 1 ] &&
	qm config "$TEMPLATE_ID" | grep -q "$REVISION"; then
	say "VM $TEMPLATE_ID is already a template at $REVISION. FORCE=1 rebuilds it."
	if exists "$BUILD_ID" && [ "$(vm_name "$BUILD_ID")" = "$BUILD_NAME" ]; then
		say "destroying build VM $BUILD_ID, left from an earlier run"
		qm stop "$BUILD_ID" >/dev/null 2>&1 || true
		qm destroy "$BUILD_ID" --purge
	fi
	say "done"
	exit 0
fi

# 2. The build VM.
if exists "$BUILD_ID"; then
	[ "$(vm_name "$BUILD_ID")" = "$BUILD_NAME" ] ||
		die "VM $BUILD_ID exists and is not $BUILD_NAME; pick another BUILD_ID"
	say "reusing build VM $BUILD_ID from an earlier run"
else
	exists "$TEMPLATE_ID" || die "VM $TEMPLATE_ID does not exist and there is no build VM to start from"
	is_template "$TEMPLATE_ID" || die "VM $TEMPLATE_ID is not a template"
	say "full-cloning template $TEMPLATE_ID to build VM $BUILD_ID"
	qm clone "$TEMPLATE_ID" "$BUILD_ID" --full --name "$BUILD_NAME" --storage "$STORAGE"
fi
# The build VM takes no VM firewall, so it reaches the mirrors. It never runs
# an errata box: it has no row on the server, which refuses its announcement.
qm set "$BUILD_ID" --onboot 0 --net0 "virtio,bridge=$BRIDGE,firewall=0" >/dev/null
rm -f "/etc/pve/firewall/$BUILD_ID.fw"
say "build VM $BUILD_ID: onboot off, net0 on $BRIDGE with no firewall"

if ! qm status "$BUILD_ID" | grep -q running; then
	say "starting build VM $BUILD_ID"
	qm start "$BUILD_ID"
fi
say "waiting for the guest agent in $BUILD_ID"
n=0
until qm agent "$BUILD_ID" ping >/dev/null 2>&1; do
	n=$((n + 1))
	[ "$n" -lt 90 ] || die "the guest agent in $BUILD_ID did not answer within 3 minutes"
	sleep 2
done

# 3. Packages.
guest "systemctl stop errata-box-ready.service || true"
# A fresh boot runs Debian's own apt timers, which hold the package locks.
say "waiting for the package locks in $BUILD_ID"
guest "for i in \$(seq 1 120); do fuser /var/lib/dpkg/lock-frontend /var/lib/apt/lists/lock >/dev/null 2>&1 || exit 0; sleep 5; done; echo the package locks stayed held for 10 minutes; exit 1"
say "installing: $PACKAGES"
guest "export DEBIAN_FRONTEND=noninteractive; apt-get update -q && apt-get install -y -q --no-install-recommends $PACKAGES && fc-cache -f"
say "installing the boot script"
script_b64=$(boot_script | base64 -w0)
guest "printf '%s' '$script_b64' | base64 -d > /usr/local/sbin/errata-box-ready.new && chmod 0755 /usr/local/sbin/errata-box-ready.new && mv /usr/local/sbin/errata-box-ready.new /usr/local/sbin/errata-box-ready && grep -q errata-gate- /usr/local/sbin/errata-box-ready && grep -q \"^net_server='$NET_SERVER'\" /usr/local/sbin/errata-box-ready"

# 4. Check what went in. The probe page mixes Latin, CJK and an emoji.
say "checking the tools and printing a probe page"
guest "ip -V; python3 --version; pdftotext -v 2>&1 | head -n 1; chromium --version; echo fonts: \$(fc-list | wc -l)"
guest "printf '<meta charset=utf-8><p>errata probe \\xe6\\x97\\xa5\\xe6\\x9c\\xac\\xe8\\xaa\\x9e \\xed\\x95\\x9c\\xea\\xb5\\xad\\xec\\x96\\xb4 \\xf0\\x9f\\x98\\x80</p>' >/tmp/probe.html && chromium --headless --no-sandbox --disable-gpu --no-pdf-header-footer --print-to-pdf=/tmp/probe.pdf file:///tmp/probe.html 2>/dev/null; pdftotext /tmp/probe.pdf - | grep 'errata probe' && pdffonts /tmp/probe.pdf"

# 5. Clean the image so each clone boots as a new machine.
say "cleaning the build VM"
guest "apt-get clean; rm -rf /var/lib/apt/lists/* /tmp/probe.* /work /usr/local/bin/errata /run/errata-box.token; rm -f /etc/ssh/ssh_host_*; cloud-init clean --logs --machine-id; journalctl --rotate >/dev/null 2>&1; journalctl --vacuum-time=1s >/dev/null 2>&1; sync"
say "shutting down build VM $BUILD_ID"
qm shutdown "$BUILD_ID" --timeout 180 || qm stop "$BUILD_ID"

# 6. Put the build in place as the template.
clones=$(grep -l "base-$TEMPLATE_ID-disk" /etc/pve/qemu-server/*.conf 2>/dev/null |
	sed 's|.*/||; s|\.conf$||' | grep -v "^$TEMPLATE_ID$" | tr "\n" " " || true)
if [ -n "$clones" ]; then
	say "the new image is ready in build VM $BUILD_ID (stopped)"
	die "template $TEMPLATE_ID still has linked clones: ${clones% }. Retire them (docs/RUNBOOK.md) and run this again"
fi
in_pool=0
if exists "$TEMPLATE_ID"; then
	pvesh get /pools/errata-boxes --output-format json 2>/dev/null |
		grep -q "\"vmid\":${TEMPLATE_ID}[,}]" && in_pool=1
	say "destroying the old template $TEMPLATE_ID"
	qm destroy "$TEMPLATE_ID" --purge
fi
say "full-cloning build VM $BUILD_ID to $TEMPLATE_ID"
if [ "$in_pool" = 1 ]; then
	qm clone "$BUILD_ID" "$TEMPLATE_ID" --full --name errata-box-template --storage "$STORAGE" --pool errata-boxes
else
	qm clone "$BUILD_ID" "$TEMPLATE_ID" --full --name errata-box-template --storage "$STORAGE"
fi
qm set "$TEMPLATE_ID" --onboot 0 --net0 "virtio,bridge=$BRIDGE" \
	--description "errata box template. $REVISION, built $(date -u +%Y-%m-%dT%H:%MZ): $PACKAGES" >/dev/null
qm template "$TEMPLATE_ID"
pveum aclmod "/vms/$TEMPLATE_ID" -user errata@pve -role ErrataBoxOps
say "template $TEMPLATE_ID rebuilt and stopped; errata@pve keeps ErrataBoxOps on it"

say "destroying build VM $BUILD_ID"
qm destroy "$BUILD_ID" --purge
say "done"
