#!/bin/sh
# Put the errata boxes on their own bridge. Run as root on the Proxmox host,
# from the host's own shell and not from inside container 100. Safe to rerun:
# each step checks what is already there (docs/RUNBOOK.md, Box network).
#
# vmbr1 has no physical port. The host holds 10.99.0.1/16 on it, forwards
# 10.99.0.0/16 and masquerades it out vmbr0. Container 100 gets eth1 at
# 10.99.0.2/16. vmbr1 has no DHCP: the server writes each box's address at
# clone (ERRATA_BOX_NET=fixed).
#
# Override with env: BRIDGE, UPLINK, HOST_ADDRESS, SUBNET, CT_ID, CT_ADDRESS.
set -eu

BRIDGE="${BRIDGE:-vmbr1}"
UPLINK="${UPLINK:-vmbr0}"
HOST_ADDRESS="${HOST_ADDRESS:-10.99.0.1/16}"
SUBNET="${SUBNET:-10.99.0.0/16}"
CT_ID="${CT_ID:-100}"
CT_ADDRESS="${CT_ADDRESS:-10.99.0.2/16}"
INTERFACES=/etc/network/interfaces
NAT_RULES=/etc/network/errata-box-nat.nft
FORWARDING=/etc/sysctl.d/99-errata-box-network.conf

say() { printf '%s\n' "box-network: $*"; }
die() { say "stopped: $*"; exit 1; }

[ "$(id -u)" = 0 ] || die "run this as root on the Proxmox host"
for tool in pct pveum ifreload ifquery nft sysctl; do
	command -v "$tool" >/dev/null || die "$tool is not here; this is not a Proxmox host"
done

# 1. The masquerade rule. vmbr1's post-up loads this file at every boot. The
# table is created and deleted first so that loading the file twice leaves one
# copy. The conntrack zone keeps a box's bridged and routed packets apart, as
# the Proxmox masquerading docs ask for guests with firewall=1.
nat=$(cat <<EOF
table ip errata_box_nat
delete table ip errata_box_nat
table ip errata_box_nat {
	chain prerouting {
		type filter hook prerouting priority raw; policy accept;
		iifname "fwbr*" ip saddr $SUBNET ct zone set 1
		iifname "fwbr*" ip daddr $SUBNET ct zone set 1
	}
	chain postrouting {
		type nat hook postrouting priority srcnat; policy accept;
		ip saddr $SUBNET oifname "$UPLINK" masquerade
	}
}
EOF
)
if [ "$(cat "$NAT_RULES" 2>/dev/null)" != "$nat" ]; then
	printf '%s\n' "$nat" >"$NAT_RULES"
	say "wrote $NAT_RULES"
fi
nft -c -f "$NAT_RULES" || die "nft refuses $NAT_RULES"

# 2. Forwarding, now and at boot.
if [ "$(cat "$FORWARDING" 2>/dev/null)" != "net.ipv4.ip_forward = 1" ]; then
	printf 'net.ipv4.ip_forward = 1\n' >"$FORWARDING"
	say "wrote $FORWARDING"
fi
sysctl -q -p "$FORWARDING"

# 3. The bridge.
if grep -qs "^iface $BRIDGE " "$INTERFACES" /etc/network/interfaces.d/*; then
	say "$BRIDGE is already in the network configuration"
else
	backup="$INTERFACES.errata-$(date -u +%Y%m%dT%H%M%SZ)"
	cp -p "$INTERFACES" "$backup"
	say "backed up $INTERFACES to $backup"
	cat >>"$INTERFACES" <<EOF

auto $BRIDGE
iface $BRIDGE inet static
	address $HOST_ADDRESS
	bridge-ports none
	bridge-stp off
	bridge-fd 0
	post-up nft -f $NAT_RULES
EOF
	if ! ifquery -a >/dev/null; then
		cp -p "$backup" "$INTERFACES"
		die "ifquery could not read $INTERFACES with $BRIDGE added; the backup is back in place"
	fi
	say "added $BRIDGE to $INTERFACES"
fi
say "ifreload -a"
ifreload -a
ip -4 addr show dev "$BRIDGE" | grep -q "inet $HOST_ADDRESS" ||
	die "$BRIDGE does not hold $HOST_ADDRESS after ifreload"
nft -f "$NAT_RULES"
say "$BRIDGE holds $HOST_ADDRESS; $SUBNET is masqueraded out $UPLINK"

# 4. The minting token may put a VM on the bridge. PVE 9 asks for SDN.Use on
# the bridge for any non-root clone with a NIC (docs/BOX.md §10).
if pveum role list --output-format json | grep -q '"roleid":"ErrataBoxNet"'; then
	pveum aclmod "/sdn/zones/localnetwork/$BRIDGE" -user errata@pve -role ErrataBoxNet
	say "errata@pve has ErrataBoxNet on $BRIDGE"
else
	die "there is no ErrataBoxNet role to give errata@pve on $BRIDGE"
fi

# 5. Container 100's second interface. This changes the network of the
# running container that runs the live server.
current=$(pct config "$CT_ID" | sed -n 's/^net1: //p')
case "$current" in
"") say "adding eth1 at $CT_ADDRESS on $BRIDGE to container $CT_ID"
	pct set "$CT_ID" -net1 "name=eth1,bridge=$BRIDGE,ip=$CT_ADDRESS" ;;
*"bridge=$BRIDGE"*"ip=$CT_ADDRESS"*) say "container $CT_ID already has net1: $current" ;;
*) die "container $CT_ID has net1 = $current; this script does not replace it" ;;
esac
n=0
until ping -c 1 -W 1 "${CT_ADDRESS%/*}" >/dev/null 2>&1; do
	n=$((n + 1))
	[ "$n" -lt 20 ] || die "container $CT_ID does not answer at ${CT_ADDRESS%/*}"
	sleep 1
done
say "container $CT_ID answers at ${CT_ADDRESS%/*}"
say "done"
