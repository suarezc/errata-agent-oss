#!/bin/sh
# Starts Xvfb, then the server. Chromium runs with a window, so it needs a
# display. The display number is the one internal/browser looks at first, so
# a browser session uses this display and starts no second Xvfb.
set -eu

: "${ERRATA_AGENT_DISPLAY:=:100}"
: "${ERRATA_AGENT_SCREEN:=1280x900x24}"
: "${ERRATA_AGENT_DATA:=/data}"

# A container started with no volume keeps its data inside itself, and the
# data is lost when the container is removed.
if [ ! -d "$ERRATA_AGENT_DATA" ]; then
    mkdir -p "$ERRATA_AGENT_DATA"
fi
# HOME is in the data directory: it is the only writable path that outlives
# the container.
: "${HOME:=$ERRATA_AGENT_DATA/home}"
export HOME
mkdir -p "$HOME" 2>/dev/null || true

if [ ! -w "$ERRATA_AGENT_DATA" ]; then
    echo "errata-agent: $ERRATA_AGENT_DATA is not writable by $(id -un) — mount a" \
         "volume there, or run with --user \$(id -u)" >&2
    exit 1
fi

if [ "${ERRATA_AGENT_BROWSER:-local}" = "local" ]; then
    Xvfb "$ERRATA_AGENT_DISPLAY" -screen 0 "$ERRATA_AGENT_SCREEN" -nolisten tcp &
    xvfb=$!
    # Fail now if the display does not come up; otherwise the first browser
    # step fails later with a less useful error.
    ready=""
    i=0
    while [ "$i" -lt 50 ]; do
        if [ -e "/tmp/.X11-unix/X${ERRATA_AGENT_DISPLAY#:}" ]; then ready=yes; break; fi
        if ! kill -0 "$xvfb" 2>/dev/null; then break; fi
        i=$((i + 1))
        sleep 0.1
    done
    if [ -z "$ready" ]; then
        echo "errata-agent: Xvfb did not come up on $ERRATA_AGENT_DISPLAY" >&2
        exit 1
    fi
    export DISPLAY="$ERRATA_AGENT_DISPLAY"
fi

exec /app/errata-agent "$@"
