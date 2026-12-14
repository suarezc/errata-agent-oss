#!/usr/bin/env bash
# What a lane is made of, in one place: whether anything is still running in
# one, how to end it, and what is kept when it closes. Sourced by
# scripts/trial-gate.sh (the lanes it runs) and scripts/sweep.sh (every lane
# left behind), so the retention rule has one definition.

# lane_pids <path> — the pids of live processes belonging to a lane, one per
# line. A process names its lane in its argv (Chromium's --user-data-dir) or
# in its environment (ERRATA_AGENT_DATA, which is where the server and the
# Xvfb under it carry it), so both are read. This shell is never in the answer:
# `pkill -f` on a lane label would also match the caller's own shell, so lanes
# are always signalled by pid.
lane_pids() {
	local path=$1 me=${BASHPID:-$$} file pid
	[ -n "$path" ] || return 0
	# Absolute, so a lane in one checkout is never taken for the same-named
	# lane in another: two worktrees both run data/ablation/gate-<hash>/…
	path=$(realpath -m -- "$path")
	# One pass over /proc rather than one grep per process: the glob is
	# expanded before grep exists, so it cannot match its own argv.
	for file in $(grep -lsaF -- "$path" /proc/[0-9]*/cmdline /proc/[0-9]*/environ \
		2> /dev/null); do
		pid=${file#/proc/}
		pid=${pid%/*}
		case "$pid" in "$me" | "$$" | "$PPID") continue ;; esac
		echo "$pid"
	done | sort -un
}

# lane_alive <pid> — true for a running process. A zombie has exited and
# only waits for its parent to reap it, so it is not alive.
lane_alive() {
	local stat
	stat=$(cat "/proc/$1/stat" 2> /dev/null) || return 1
	stat=${stat##*) }
	[ "${stat%% *}" != Z ]
}

# lane_kill <pid>... — TERM, up to twenty seconds, KILL. By pid and never by
# pattern. A lane server quits Chrome, websockify, x11vnc and Xvfb with a
# second of grace each, so a shorter wait leaves them behind.
lane_kill() {
	local pid alive
	for pid in "$@"; do
		[ -n "$pid" ] || continue
		kill -0 "$pid" 2> /dev/null || continue
		kill -TERM "$pid" 2> /dev/null
	done
	for _ in $(seq 200); do
		alive=""
		for pid in "$@"; do
			[ -n "$pid" ] && lane_alive "$pid" && alive=yes
		done
		[ -n "$alive" ] || return 0
		sleep 0.1
	done
	for pid in "$@"; do
		[ -n "$pid" ] && kill -KILL "$pid" 2> /dev/null
	done
	return 0
}

# lane_cache <data> — the one thing a closed lane does not keep: the browser
# profiles under its data directory. Everything else — the record, the
# results, the screenshots, the logs — stays for good.
lane_cache() { echo "$1/browsers"; }

# lane_bytes <path> — how big it is, 0 for what is not there.
lane_bytes() {
	local size
	[ -e "$1" ] || { echo 0; return 0; }
	size=$(du -sb "$1" 2> /dev/null | cut -f1)
	echo "${size:-0}"
}

# lane_retain <data> [--dry-run] — apply the retention rule to one lane's data
# directory and print what it came to, in bytes.
lane_retain() {
	local data=$1 dry=${2:-} cache bytes
	cache=$(lane_cache "$data")
	bytes=$(lane_bytes "$cache")
	if [ "$bytes" != "0" ] && [ "$dry" != "--dry-run" ]; then
		rm -rf "$cache"
	fi
	echo "$bytes"
}
