#!/bin/sh
# errata-box-ready: announce this box to its server, save the exec token in the
# answer, fetch the errata binary and run it as the exec server. The boot unit
# runs it after cloud-init has set the hostname, errata-box-<vmid>-<nonce>,
# which is the box's only credential (docs/BOX.md §11).
set -eu

ready='@ERRATA_READY@'
bridge='@ERRATA_BRIDGE@'
net_gateway='@ERRATA_NET_GATEWAY@'
net_server='@ERRATA_NET_SERVER@'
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
