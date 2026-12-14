#!/bin/sh
# Moves the errata boxes onto vmbr1 with fixed addresses (docs/RUNBOOK.md, Box
# network): the host network, template rev4, the server's .env and a restart.
# Run as root from the Proxmox host's own shell, not from container 100, with
# box-network.sh and box-template.sh next to this file. Safe to rerun.
#
# If it stops after stopping live, it starts live again before it exits.
#
# Settings, from the environment:
#   OWNER  required. The user in container CT that runs the server as a systemd
#          user service named errata-agent.
#   TREE   the server's checkout in that container (/home/$OWNER/errata-agent)
#   CT     the container's id (100)
set -eu

CT="${CT:-100}"
OWNER="${OWNER:?set OWNER to the user that runs the server in container CT}"
TREE="${TREE:-/home/$OWNER/errata-agent}"
HERE=$(cd "$(dirname "$0")" && pwd)

step=start
stopped=""
finished=""
say() { step=$1; shift; printf '\n== %s %s\n' "$step" "$*"; }
die() { printf '\nSTOPPED at %s: %s\n' "$step" "$*"; exit 1; }
as_owner() {
	pct exec "$CT" -- runuser -u "$OWNER" -- \
		env HOME="/home/$OWNER" XDG_RUNTIME_DIR="/run/user/$(pct exec "$CT" -- id -u "$OWNER")" "$@"
}
live() {
	as_owner systemctl --user "$1" errata-agent && return 0
	printf 'Could not %s live from here. Run on the server: systemctl --user %s errata-agent, then press Enter. ' "$1" "$1"
	read -r _ </dev/tty
}
# shellcheck disable=SC2329  # run by the EXIT trap.
on_exit() {
	code=$?
	[ -n "$finished" ] && return
	printf '\nSTOPPED at %s (exit %s)\n' "$step" "$code"
	if [ -n "$stopped" ]; then
		echo "live was stopped by this script; starting it again"
		live start || true
	fi
}
trap on_exit EXIT
clones() {
	grep -l base-9200-disk /etc/pve/qemu-server/*.conf 2>/dev/null |
		sed 's|.*/||; s|\.conf$||' | grep -v '^9200$' | tr '\n' ' ' || true
}

[ "$(id -u)" = 0 ] || die "run this as root on the Proxmox host"
command -v pct >/dev/null || die "this is not the Proxmox host"
for script in box-network.sh box-template.sh; do
	[ -f "$HERE/$script" ] || die "$HERE/$script is missing"
done
as_owner test -f "$TREE/.env" || die "container $CT has no $TREE/.env"

if qm list | grep -q errata-gate-; then
	printf 'Gate boxes exist, so a gate run may be going. Step 3 destroys them. Press Enter to go on, Ctrl-C to stop. '
	read -r _ </dev/tty
fi

say 1/6 "host network: vmbr1, forwarding, masquerade, token grant, eth1 on CT $CT"
sh "$HERE/box-network.sh"

say 2/6 "container $CT addresses"
pct exec "$CT" -- ip -br addr show eth0
pct exec "$CT" -- ip -br addr show eth1 | grep -q 10.99.0.2 || die "container $CT has no 10.99.0.2 on eth1"

say 3/6 "template rev4 (the first pass builds the image while live runs, 5-10 min)"
if qm config 9200 | grep -q errata-template-rev4; then
	echo "9200 is already rev4"
elif sh "$HERE/box-template.sh"; then
	echo "template built with no clones to clear"
else
	[ -n "$(clones)" ] || die "box-template.sh stopped for another reason; live is still up"
	echo "linked clones of 9200: $(clones)"
	echo "stopping live"
	stopped=1
	live stop
	for id in $(clones); do
		name=$(qm config "$id" | sed -n 's/^name: //p')
		case "$name" in
		errata-box-*|errata-gate-*) qm stop "$id" || true; qm destroy "$id" --purge ;;
		*) die "VM $id ($name) is a linked clone of 9200 and not a box: retire it by hand, then rerun" ;;
		esac
	done
	sh "$HERE/box-template.sh"
fi
qm config 9200 | grep -q errata-template-rev4 || die "9200 is not rev4"

say 4/6 "box network settings in $TREE/.env"
# shellcheck disable=SC2016  # $1 is expanded by the inner shell.
as_owner sh -c 'if grep -q "^ERRATA_BOX_NET=" "$1"; then echo ".env already has ERRATA_BOX_NET; left as it is"; else printf "ERRATA_BOX_NET=fixed\nERRATA_BOX_NET_BRIDGE=vmbr1\nERRATA_BOX_NET_GATEWAY=10.99.0.1\nERRATA_BOX_NET_SERVER=10.99.0.2\n" >>"$1" && echo "added four lines"; fi' _ "$TREE/.env"

say 5/6 "live"
if [ -n "$stopped" ]; then
	live start
	stopped=""
else
	echo "live was not stopped; restarting it so it reads the settings"
	live restart
fi

say 6/6 "waiting for a box on vmbr1 to answer (up to 5 min)"
n=0
while [ "$n" -lt 60 ]; do
	for id in $(qm list | awk '/errata-box-/ {print $1}'); do
		addr=$(qm config "$id" | sed -n 's/^ipconfig0: ip=\([0-9.]*\).*/\1/p')
		[ -n "$addr" ] || continue
		if curl -fsS -m 3 "http://$addr:8080/health" >/dev/null 2>&1; then
			qm config "$id" | grep -E '^(net0|ipconfig0):'
			echo "box $id answers at $addr"
			finished=1
			printf '\n== done: boxes are on vmbr1 and live is up\n'
			exit 0
		fi
	done
	n=$((n + 1))
	sleep 5
done
die "no box answered on vmbr1 in 5 minutes. Rollback: docs/RUNBOOK.md, Box network, Roll back"
