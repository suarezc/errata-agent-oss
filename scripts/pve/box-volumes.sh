#!/bin/sh
# Lists ZFS volumes of errata boxes whose VM no longer exists, and destroys
# them only after the operator types yes. Run as root on the Proxmox host.
# A failed `qm destroy` can leave a box's disk or cloud-init volume behind,
# and a clone into the same VMID then fails on it.
#
# Only VMIDs FIRST..LAST are looked at (default 9299-9449: the template build
# VM, live boxes and gate boxes). base- volumes are never listed.
set -eu

FIRST="${FIRST:-9299}"
LAST="${LAST:-9449}"

[ "$(id -u)" = 0 ] || { echo "run this as root on the Proxmox host"; exit 1; }
command -v zfs >/dev/null || { echo "zfs is not here"; exit 1; }

orphans=""
for vol in $(zfs list -H -t volume -o name); do
	disk=${vol##*/}
	case "$disk" in
	vm-*-*) ;;
	*) continue ;;
	esac
	id=${disk#vm-}
	id=${id%%-*}
	case "$id" in
	*[!0-9]*|"") continue ;;
	esac
	[ "$id" -ge "$FIRST" ] && [ "$id" -le "$LAST" ] || continue
	if ls /etc/pve/nodes/*/qemu-server/"$id".conf /etc/pve/nodes/*/lxc/"$id".conf >/dev/null 2>&1; then
		continue
	fi
	if grep -rqs -- "$disk" /etc/pve/nodes/*/qemu-server/ /etc/pve/nodes/*/lxc/; then
		echo "kept $vol: a guest config names it"
		continue
	fi
	orphans="$orphans $vol"
done

if [ -z "$orphans" ]; then
	echo "no box volumes without a VM in $FIRST-$LAST"
	exit 0
fi
echo "box volumes with no VM:"
for vol in $orphans; do
	zfs list -H -o name,used "$vol"
done
printf 'Type yes to destroy them, anything else to keep them: '
read -r answer </dev/tty
[ "$answer" = yes ] || { echo "kept all of them"; exit 0; }
for vol in $orphans; do
	if zfs destroy "$vol"; then
		echo "destroyed $vol"
	else
		echo "could not destroy $vol (snapshots or in use); left it"
	fi
done
