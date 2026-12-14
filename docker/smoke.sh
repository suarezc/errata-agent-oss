#!/bin/sh
# The box, run once: does an agent come up in it, and does a message reach it?
#
# On the scripted mock, so nothing here calls a model and nothing leaves the
# machine. What it proves is the part the unit tests cannot: that the binary
# in the image starts, that Xvfb comes up under the entrypoint, that /status
# answers on the port, and that a message posted to the API is read and comes
# back with the reply the mock model writes.
set -eu

image="${IMAGE:-errata-agent:latest}"
name="errata-smoke-$$"
port="${SMOKE_PORT:-3971}"
token="smoke-$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
data="$(mktemp -d)"

runner=""
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    runner="docker"
elif command -v podman >/dev/null 2>&1 && podman info >/dev/null 2>&1; then
    runner="podman"
elif command -v buildah >/dev/null 2>&1; then
    # For machines where podman cannot map a range of subuids (see
    # docker/build.sh). buildah's own run works as uid 0, on the host's network,
    # on a display of its own. It is not a container the way the other two are,
    # but it shows that the image's binary starts, its Xvfb comes up under the
    # entrypoint, and the API answers.
    runner="buildah"
else
    echo "no container runtime on this machine: docker has no daemon, podman" >&2
    echo "cannot map subuids here (see docker/build.sh), and" >&2
    echo "buildah is not installed either." >&2
    exit 1
fi

if [ "$runner" = "buildah" ]; then
    exec buildah unshare -- "$(dirname "$0")/smoke-buildah.sh" "$image" "$port" "$token" "$data"
fi

# The files in $data belong to the image's user, so a container empties it.
cleanup() {
    $runner rm -f "$name" >/dev/null 2>&1 || true
    $runner run --rm --user 0:0 --entrypoint sh -v "$data:/data" "$image" \
        -c 'find /data -mindepth 1 -delete' >/dev/null 2>&1 || true
    rm -rf "$data" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

# The image's user is not this one, and mktemp made the directory 0700.
chmod 777 "$data"

echo "smoke: $runner run $image on 127.0.0.1:$port"
$runner run -d --name "$name" \
    -p "127.0.0.1:$port:3839" \
    -v "$data:/data" \
    -e ERRATA_AGENT_MODEL_PROVIDER=mock \
    -e ERRATA_AGENT_TOKEN="$token" \
    -e ERRATA_AGENT_BROWSER=local \
    "$image" serve >/dev/null

# The agent, answering. A container that comes up and then falls over is the
# case this waits through rather than races.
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
    $runner logs "$name" 2>&1 | tail -30 >&2
    exit 1
fi

# One message, read by the scripted mock, and the reply it sends.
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

# And it is on the record: a message that opened work left a task behind.
tasks="$(curl -fsS -H "Authorization: Bearer $token" "http://127.0.0.1:$port/tasks")"
case "$tasks" in
    *'"id"'*) ;;
    *) echo "smoke: nothing is on the record: $tasks" >&2; exit 1 ;;
esac

# And the screen the entrypoint brought up for the browser to be headful on.
if ! $runner exec "$name" sh -c '[ -e /tmp/.X11-unix/X100 ]'; then
    echo "smoke: Xvfb did not come up on :100" >&2
    $runner logs "$name" 2>&1 | tail -20 >&2
    exit 1
fi

echo "smoke: ok — the box came up, read a message and put it on the record"
