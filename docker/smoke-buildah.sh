#!/bin/sh
# The smoke, on a machine whose only container runtime is buildah.
#
# It asks the same three questions as docker/smoke.sh (does the agent come up,
# does a message reach it, is it on the record) of a build container instead of
# a run container, because podman cannot make one there (docker/build.sh says
# why). It differs in three ways: it runs as uid 0 rather than the image's
# user, it uses the host's network, and it uses a high display number so that
# it does not meet the host's own displays.
#
# It is called by docker/smoke.sh, inside `buildah unshare`.
set -eu

image="$1"
port="$2"
token="$3"
data="$4"
display="${SMOKE_DISPLAY:-:150}"

store="--storage-driver vfs --storage-opt vfs.ignore_chown_errors=true"
chmod 777 "$data"

container="$(buildah $store from --isolation oci "$image")"
# Stop everything this started. The container's processes are in the host's
# process table, so they are ended by name.
cleanup() {
    kill %1 2>/dev/null || true
    pkill -f "Xvfb $display" 2>/dev/null || true
    pkill -f "/app/errata-agent serve" 2>/dev/null || true
    buildah $store rm "$container" >/dev/null 2>&1 || true
    rm -rf "$data"
}
trap cleanup EXIT INT TERM

echo "smoke: buildah run $image on 127.0.0.1:$port (display $display, uid 0)"
buildah $store run --isolation oci --net host --user 0:0 \
    -v "$data:/data" \
    -e ERRATA_AGENT_MODEL_PROVIDER=mock \
    -e ERRATA_AGENT_TOKEN="$token" \
    -e ERRATA_AGENT_HOST=127.0.0.1 \
    -e ERRATA_AGENT_PORT="$port" \
    -e ERRATA_AGENT_DISPLAY="$display" \
    -e ERRATA_AGENT_BROWSER=local \
    "$container" -- /app/entrypoint.sh serve >/tmp/errata-smoke.log 2>&1 &

up=""
i=0
while [ "$i" -lt 60 ]; do
    if curl -fsS -H "Authorization: Bearer $token" \
        "http://127.0.0.1:$port/status" >/dev/null 2>&1; then
        up=yes
        break
    fi
    i=$((i + 1))
    sleep 1
done
if [ -z "$up" ]; then
    echo "smoke: /status never answered" >&2
    tail -20 /tmp/errata-smoke.log >&2
    exit 1
fi

taken="$(curl -fsS -X POST \
    -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
    -d '{"text":"what is on at the Gershwin?"}' \
    "http://127.0.0.1:$port/messages")"
case "$taken" in
    *'"taskId"'*) ;;
    *) echo "smoke: the message was not taken: $taken" >&2; exit 1 ;;
esac

said=""
i=0
while [ "$i" -lt 30 ]; do
    said="$(curl -fsS -H "Authorization: Bearer $token" \
        "http://127.0.0.1:$port/events?type=channel.outbound&limit=5")"
    case "$said" in
        *'"channel.outbound"'*) break ;;
    esac
    said=""
    i=$((i + 1))
    sleep 1
done
if [ -z "$said" ]; then
    echo "smoke: the agent sent no reply" >&2
    exit 1
fi
echo "smoke: the agent replied"

tasks="$(curl -fsS -H "Authorization: Bearer $token" "http://127.0.0.1:$port/tasks")"
case "$tasks" in
    *'"id"'*) ;;
    *) echo "smoke: nothing is on the record: $tasks" >&2; exit 1 ;;
esac

# The screen the entrypoint brought up. It is asked for by process rather
# than by socket: this container shares the host's process table and not its
# /tmp, so the socket is inside and the process is visible here.
if ! pgrep -f "Xvfb $display" >/dev/null 2>&1; then
    echo "smoke: Xvfb did not come up on $display" >&2
    tail -20 /tmp/errata-smoke.log >&2
    exit 1
fi

echo "smoke: ok — the container started, took a message and recorded it"
