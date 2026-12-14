#!/usr/bin/env bash
# `make sweep` — the lanes left behind, read and tidied.
#
# A lane is closed when no live process names its data directory. A closed one
# keeps everything it recorded — the record, the results, the screenshots, the
# logs — and loses the browser profiles under it, which are Chromium's caches
# and nothing else. A lane whose only
# live processes are the browser, with no server left, is an orphan: those are
# killed by pid and the lane is then closed.
#
#   SWEEP_ROOT   where to look, space separated (default the two below)
#   --dry-run    say what would go, remove nothing
set -u

cd "$(dirname "$0")/.." || exit 1
# shellcheck source=scripts/lane-lib.sh
. scripts/lane-lib.sh

DRY=""
for arg in "$@"; do
	case "$arg" in
		--dry-run) DRY=--dry-run ;;
		*) echo "usage: $0 [--dry-run]" >&2; exit 2 ;;
	esac
done
ROOTS=${SWEEP_ROOT:-data/ablation data/trial-gate}

# The processes that are only a browser: a lane holding these and nothing else
# has no server behind them, so they are somebody's memory running for nothing.
browser_only() {
	local pid comm
	for pid in "$@"; do
		comm=$(cat "/proc/$pid/comm" 2> /dev/null) || continue
		case "$comm" in
			Xvfb | chrome | chromium | headless_shell | x11vnc | websockify) ;;
			*) return 1 ;;
		esac
	done
	return 0
}

total=0
lanes=0
for root in $ROOTS; do
	root=$(realpath -m -- "$root")
	[ -d "$root" ] || continue
	# The browser directories are pruned rather than walked: the whole point
	# of this is that they are large.
	while IFS= read -r data; do
		[ -n "$data" ] || continue
		lanes=$((lanes + 1))
		state=closed
		# shellcheck disable=SC2207
		pids=($(lane_pids "$data"))
		if [ ${#pids[@]} -gt 0 ]; then
			if browser_only "${pids[@]}"; then
				state="orphan → closed (killed ${#pids[@]})"
				[ -n "$DRY" ] || lane_kill "${pids[@]}"
			else
				echo "$data · live (${#pids[@]} processes) · nothing removed"
				continue
			fi
		fi
		bytes=$(lane_retain "$data" $DRY)
		total=$((total + bytes))
		if [ "$bytes" = "0" ]; then
			echo "$data · $state · nothing to drop"
		else
			echo "$data · $state · browsers ${DRY:+would be }removed, $bytes bytes"
		fi
	done < <(find "$root" -type d -name browsers -prune -printf '%h\n' \
		-o -type f -name errata-agent.db -printf '%h\n' 2> /dev/null | sort -u)
done
echo "$lanes lane(s) · $total bytes${DRY:+ would be} freed"
