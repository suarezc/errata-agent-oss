#!/usr/bin/env bash
# The prompt gate's run: the whole checklist, live, on the text in this tree.
#
# One lane per *condition*, not per file: its own copy of the base record, its
# own private server on its own port, its own Twilio stub so nothing reaches a
# phone, and its own results directory. The lanes go through a queue, GATE_PARALLEL
# wide, so the run's wall is the longest condition plus the queue behind it
# rather than the sum of them.
# When every lane is in it asks the summariser which conditions to run again:
# those with a check that passes in trials/gate.json and failed or went unread
# here, and those whose record lists a failure outside the agent, such as a
# failed model call. It runs those once more into `rerun/`, then summarises
# (`errata-agent trial gate-summary`). A flip is a regression only when it
# fails again. The summary is not written while a
# condition has no clean record on either pass, when the run has fewer
# conditions than the pin, or when the harness fingerprint is not the pin's.
#
# This spends money. `make prompt-gate` is the way to run it.
#
# It needs:
#   - a signed-in record (the codex-oauth row in GATE_SIGNIN_DB);
#   - BRAVE_API_KEY in .env, unless BRAVE=0;
#   - a Proxmox host with the box template, unless GATE_BOXES=0;
#   - python3, curl and flock.
#
# Gate boxes. With GATE_BOXES=1 (the default) each lane's server keeps one
# Proxmox box warm and holds at most two, so the agent and one worker at a
# time have the `bash` tool and the `errata` binary on a box. A lane's box is named errata-gate-<lane port>-<vmid>-<hex>
# and takes a VMID from its slot's four in 9400–9447; live boxes are
# errata-box- in 9300–9399. The lane server listens on every address of this
# machine on its own port under a token made for the run, and the box reaches
# it at GATE_BOX_ADDRESS. A lane waits for its box to answer before its
# condition starts. A lane whose box does not answer runs no condition and
# writes a record that names the failure, which the summary lists as infra and
# refuses. Each lane's boxes are destroyed when it ends, and its slot's VMIDs
# go to another lane only after the host has destroyed them. Every gate box is
# destroyed before the first lane and again when the run ends, so only one
# gate run with boxes runs at a time (a lock in ~/.cache). The Proxmox host
# needs 2 GiB of free memory per box, 48 GiB for twelve lanes at once, and a
# template (9200) built by the current scripts/pve/box-template.sh, whose boot
# script sends a gate box to its lane's port (docs/RUNBOOK.md, Gate boxes).
#
# Knobs, all by environment:
#
#   GATE_BASE_DB    the base record every lane copies. It carries the test
#                   site's account, the Twilio login and the sign-in. Unset,
#                   one is built into $GATE_OUT/base.db by `errata-agent trial
#                   base`, which is the only thing this needs that is not in
#                   the tree. Set, it is checked for a sign-in and not built.
#   GATE_SIGNIN_DB  the record the sign-in is copied from (default
#                   $PWD/data/errata-agent.db, the one this machine's server runs
#                   on). It is read for its codex-oauth row and nothing else.
#                   No sign-in, no run: a lane on the mock closes with checks,
#                   a cost and no model call, and none of it is a reading.
#   GATE_MOCK=1     run every lane on the scripted mock on purpose — the gate
#                   exercising itself. Nothing it reports is a live reading,
#                   and the summary is written only because this said so.
#   GATE_BIN        the agent under test (default out/errata-agent-gate-<hash>).
#                   Never out/errata-agent: that is the live binary.
#   GATE_SITEBIN    the internal test site (default out/testsite).
#   GATE_OUT        where the records go (default data/trial-gate/<hash>-<utc time>).
#   GATE_FILES      the trials files the gate runs (default every file but
#                   trials/default.json, which carries no checks;
#                   trials/contention.json; and trials/race.json).
#   GATE_ONLY       conditions to run, `<file>/<condition>` one per line (the
#                   names gate-summary prints), out of GATE_FILES. A partial
#                   run is a reading, never a pin: it implies GATE_SUMMARY=0.
#   GATE_PARALLEL   how many lanes run at once (default 12).
#   GATE_BOXES=0    run the lanes without boxes: the model has no `bash`.
#   GATE_BOX_PARALLEL
#                   how many lanes with boxes run at once, at most 12 (default
#                   12). GATE_PARALLEL is lowered to it.
#   GATE_BOX_WAIT   seconds a lane waits for its box to answer (default 240).
#   GATE_BOX_ADDRESS
#                   this machine's address on the Proxmox network, which a box
#                   reaches its lane at (default the host in .env's
#                   ERRATA_BOX_HOME, or ERRATA_BOX_NET_SERVER when .env has
#                   ERRATA_BOX_NET=fixed). The ERRATA_PVE_* and ERRATA_BOX_NET*
#                   lines of .env are passed to each lane without being printed.
#   GATE_BOX_EXEC_PORT
#                   the port a box's exec daemon answers /health on (8080).
#   GATE_BRIDGE     the `errata` binary a box fetches from its lane (default
#                   out/errata-gate-<hash>, which `make prompt-gate` builds).
#   GATE_PORT       the first lane's server port; lane n takes GATE_PORT+n and
#                   its stub GATE_PORT+n+200 (default 4100, clear of 3839 and
#                   3900, which are live, and of the sites below).
#   GATE_SITE_PORT  the first test-site port (default 3952); a site takes
#                   GATE_SITE_PORT+n, which stays under GATE_PORT. A condition
#                   that reads the site gets one of its own: the ledger is
#                   emptied before a condition and read after it, so two
#                   conditions on one site read each other's traffic and wipe
#                   each other's (scripts/ablation/README.md).
#   GATE_OWNER_NAME GATE_OWNER_EMAIL GATE_OWNER_PHONE GATE_TZ
#                   who the built base record says the agent works for
#                   (defaults Alex Rivera, alex@errata.example, a number no
#                   carrier routes, America/New_York). A condition that fills
#                   a form reads the name and the email off that row, so a
#                   base without them is a lane that stops to ask.
#   GATE_KNOWN      checks allowed to fail, one full name per line, added to
#                   the list the previous summary carried. A name has spaces
#                   in it, so the separator is a newline.
#   GATE_SUMMARY=0  run the lanes and leave the summarising — and with it the
#                   rerun of whatever flipped — to the caller.
#   MODEL AEFFORT TIER REFFORT BROWSER
#                   the settings every lane's server runs under. They, the
#                   parallel count, GATE_BOXES and BRAVE go into the harness
#                   fingerprint.
#   GATE_REBASELINE=1
#                   write this run as the pin without comparing it with the old
#                   one. A harness change needs one such run.
#   WAIT            how long a condition may take, for every lane. Unset, each
#                   file's lanes take their own: scheduling's clock is pinned
#                   and never ticks, so 90s there is the whole condition.
#   BRAVE=0         give the lanes no search index, so each seat uses the
#                   model provider's hosted search. Unset or 1, the lanes get
#                   the index: the BRAVE_API_KEY line is read out of .env and
#                   passed to the server without being printed.
set -u

cd "$(dirname "$0")/.." || exit 1
# shellcheck source=scripts/lane-lib.sh
. scripts/lane-lib.sh
HASH=$(git rev-parse --short HEAD 2>/dev/null || echo dev)

BIN=${GATE_BIN:-out/errata-agent-gate-$HASH}
SITEBIN=${GATE_SITEBIN:-out/testsite}
# One run, one directory: a second run on the same head never writes over
# the first's records.
RUN=$HASH-$(date -u +%Y%m%dT%H%M%SZ)
OUT=$(realpath -m -- "${GATE_OUT:-data/trial-gate/$RUN}")
ROOT=$PWD/data/ablation/gate-$RUN
PORT=${GATE_PORT:-4100}
SITE_PORT=${GATE_SITE_PORT:-3952}
PARALLEL=${GATE_PARALLEL:-12}
SIGNIN_DB=${GATE_SIGNIN_DB:-$PWD/data/errata-agent.db}
MOCK=${GATE_MOCK:-}
# A mock lane sends no live query unless BRAVE=1 says so.
if [ -n "$MOCK" ]; then BRAVE=${BRAVE:-0}; fi
FILES=${GATE_FILES:-trials/testsite.json trials/scheduling.json trials/reads.json trials/reads-unseeded.json trials/correction.json trials/comparables.json trials/memory.json trials/memory-worker.json trials/lookups.json trials/watch.json}
LANE_PATH="$HOME/.local/bin:$HOME/.local/go/bin:/usr/local/bin:/usr/bin:/bin"
# A lane server may listen beyond this machine, so its token is made per run.
TOKEN=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
BOXES=${GATE_BOXES:-1}
BOX_PARALLEL=${GATE_BOX_PARALLEL:-12}
BOX_WAIT=${GATE_BOX_WAIT:-240}
BOX_EXEC_PORT=${GATE_BOX_EXEC_PORT:-8080}
BRIDGE=${GATE_BRIDGE:-out/errata-gate-$HASH}
# Lane slot k mints in BOX_FIRST+4k .. BOX_FIRST+4k+3. A lane holds at most
# two boxes, and the other two VMIDs let it replace them.
BOX_PREFIX=errata-gate-
BOX_FIRST=9400
BOX_LAST=9449
BOX_SPAN=4
BOX_SLOTS=12

for path in "$BIN" "$SITEBIN"; do
	[ -e "$path" ] || { echo "$path is missing" >&2; exit 2; }
done
PVE=()
if [ "$BOXES" = 1 ]; then
	[ -e "$BRIDGE" ] || { echo "$BRIDGE is missing: a box fetches it from its lane" >&2; exit 2; }
	BRIDGE=$(realpath -- "$BRIDGE")
	case "$BOX_PARALLEL" in
		'' | *[!0-9]*) echo "GATE_BOX_PARALLEL=$BOX_PARALLEL is not a number" >&2; exit 2 ;;
	esac
	if [ "$BOX_PARALLEL" -lt 1 ] || [ "$BOX_PARALLEL" -gt "$BOX_SLOTS" ]; then
		echo "GATE_BOX_PARALLEL is $BOX_PARALLEL; 9400–9447 hold $BOX_SLOTS lanes of $BOX_SPAN" >&2
		exit 2
	fi
	[ "$PARALLEL" -gt "$BOX_PARALLEL" ] && PARALLEL=$BOX_PARALLEL
	[ -r .env ] || { echo ".env is missing: the lanes read the Proxmox settings from it" >&2; exit 2; }
	grep -q "^ERRATA_PVE_TOKEN_SECRET=." .env ||
		{ echo ".env has no ERRATA_PVE_TOKEN_SECRET: set GATE_BOXES=0 to run without boxes" >&2; exit 2; }
	for name in ERRATA_PVE_URL ERRATA_PVE_TOKEN_ID ERRATA_PVE_TOKEN_SECRET ERRATA_PVE_NODE \
		ERRATA_PVE_INSECURE ERRATA_BOX_NET ERRATA_BOX_NET_BRIDGE ERRATA_BOX_NET_GATEWAY \
		ERRATA_BOX_NET_SERVER; do
		line=$(grep -m1 "^$name=" .env) && PVE+=("$line")
	done
	address=$(sed -n 's|^ERRATA_BOX_HOME=["'\'']*[a-z]*://\([^:/"'\'']*\).*|\1|p' .env | head -n 1)
	if grep -q "^ERRATA_BOX_NET=[\"']*fixed" .env; then
		address=$(sed -n 's|^ERRATA_BOX_NET_SERVER=["'\'']*\([0-9.]*\).*|\1|p' .env | head -n 1)
		address=${address:-10.99.0.2}
	fi
	ADDRESS=${GATE_BOX_ADDRESS:-$address}
	[ -n "$ADDRESS" ] ||
		{ echo "GATE_BOX_ADDRESS is unset and .env has no ERRATA_BOX_HOME to take it from" >&2; exit 2; }
fi
if [ "${BRAVE:-1}" != 0 ] && ! grep -q "^BRAVE_API_KEY=." .env 2> /dev/null; then
	echo ".env has no BRAVE_API_KEY: set BRAVE=0 to run the lanes on the provider's hosted search" >&2
	exit 2
fi
for file in $FILES; do
	# $OUT/rerun is the second pass, so a file of that name would be read as
	# one (internal/trial.GateRerunDir).
	[ "$(basename "$file" .json)" = rerun ] &&
		{ echo "a trials file may not be named rerun" >&2; exit 2; }
done
case "$BIN" in
	out/errata-agent|./out/errata-agent)
		echo "out/errata-agent is the deployed binary; build the gate its own" >&2
		exit 2 ;;
esac

# The seeding a file's conditions need before their servers are started, and
# the wall one of them may take. Read off the conditions: correction opens on
# a record the agent already got wrong, reads asks about a city nobody has
# told it, memory-worker opens on a person file, lookups opens on an owner
# away on a trip, and the rest start from the base record as it is. A memory
# condition seeds its own record.
seeding() {
	case "$1" in
		correction) echo seed ;;
		reads) echo seed-city ;;
		memory-worker) echo seed-memory ;;
		lookups) echo seed-trip ;;
		*) echo "" ;;
	esac
}
walling() {
	if [ -n "${WAIT:-}" ]; then echo "$WAIT"; return; fi
	case "$1" in
		scheduling) echo 90s ;;
		*) echo 8m ;;
	esac
}

if [ -e "$ROOT" ]; then
	echo "$ROOT exists: a run never writes over another run's records" >&2
	exit 1
fi
mkdir -p "$ROOT" "$OUT"
SETTINGS="model=${MODEL:-gpt-5.6-terra} effort=${AEFFORT:-high} tier=${TIER:-priority}"
SETTINGS+=" writer=${REFFORT:-high} browser=${BROWSER:-local} parallel=$PARALLEL brave=${BRAVE:-1}"
SETTINGS+=" boxes=$BOXES"
"$BIN" trial fingerprint --settings "$SETTINGS" > "$OUT/harness" ||
	{ echo "the harness fingerprint could not be taken" >&2; exit 2; }

# A killed run leaves lanes whose only live processes are a browser, and twelve
# lanes on top of those run this machine out of displays and memory.
# sweep.sh kills them by pid and keeps every record and log.
scripts/sweep.sh || true

# gate_boxes <flags> — `errata-agent trial gate-boxes` with the Proxmox
# settings, which it prints nothing of.
gate_boxes() {
	env -i HOME="$HOME" PATH="$LANE_PATH" "${PVE[@]}" ERRATA_BOX_HOME="http://$ADDRESS:$PORT" \
		"$BIN" trial gate-boxes "$@"
}
# box_count <data> — how many boxes a lane's record says it minted.
# box_address <data> — the address of a box that announced itself, or nothing.
box_count() {
	local count
	count=$(box_query "$1" "select count(*) from boxes")
	echo "${count:-0}"
}
box_address() {
	box_query "$1" "select address from boxes where state in ('ready','leased') and address != '' order by vmid limit 1"
}
box_query() {
	python3 - "$1/errata-agent.db" "$2" 2> /dev/null <<-'PYX'
		import sqlite3, sys
		db = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
		row = db.execute(sys.argv[2]).fetchone()
		print(row[0] if row else "")
	PYX
}
# await_box <data> — the address of the lane's box once its exec daemon
# answers, or nothing after BOX_WAIT seconds.
await_box() {
	local address deadline=$((SECONDS + BOX_WAIT))
	while [ "$SECONDS" -lt "$deadline" ]; do
		address=$(box_address "$1")
		if [ -n "$address" ] &&
			curl -sf --max-time 3 "http://$address:$BOX_EXEC_PORT/health" > /dev/null 2>&1; then
			echo "$address"
			return 0
		fi
		sleep 0.5
	done
	return 1
}
# no_box <results dir> <condition> <why> — the record of a lane that ran no
# condition because it had no box. The summary reads it as a failure outside
# the agent.
no_box() {
	python3 - "$@" <<-'PYX'
		import json, os, sys
		out, name, why = sys.argv[1:4]
		with open(os.path.join(out, "no-box.json"), "w") as f:
		    json.dump({"name": name, "infra": [why]}, f)
	PYX
}
# await_port <port> — returns once something listens on 127.0.0.1:<port>, or
# after five seconds.
await_port() {
	local _
	for _ in $(seq 1 50); do
		(: < "/dev/tcp/127.0.0.1/$1") 2> /dev/null && return 0
		sleep 0.1
	done
	return 0
}
# take_slot — a free lane slot, 0 to BOX_PARALLEL-1. The lock is an O_EXCL create:
# uutils mkdir (Ubuntu 26.04) can tell two racing callers both succeeded.
take_slot() {
	local k
	for _ in $(seq 1 600); do
		for k in $(seq 0 $((BOX_PARALLEL - 1))); do
			(set -o noclobber; : > "$PIDS/slots/$k") 2> /dev/null && { echo "$k"; return 0; }
		done
		sleep 0.2
	done
	return 1
}
# A run destroys every gate box when it starts and when it ends, so a second
# run with boxes is refused while this one holds the lock. Every process a
# lane starts has the lock's fd closed.
BOXLOCK=""
if [ "$BOXES" = 1 ]; then
	mkdir -p "$HOME/.cache"
	exec 9> "$HOME/.cache/errata-gate-boxes.lock"
	flock -n 9 || {
		echo "another gate run holds the gate boxes ($HOME/.cache/errata-gate-boxes.lock)" >&2
		exit 1
	}
	BOXLOCK=yes
	left=$(gate_boxes --prefix "$BOX_PREFIX" --vmids "$BOX_FIRST-$BOX_LAST") ||
		{ echo "the gate boxes left from an earlier run were not all destroyed: $left" >&2; exit 2; }
	echo "gate boxes left from an earlier run: $left"
fi

# Every lane's base record. Built here when the caller named none, so that
# running the gate needs nothing out of anybody's scratch directory. It
# carries the sign-in or the run does not start: a record without one answers
# every lane on the scripted mock.
[ -n "$MOCK" ] && echo "GATE_MOCK=1 · every lane is a mock lane: nothing this run reports is a live reading"
if [ -z "${GATE_BASE_DB:-}" ]; then
	GATE_BASE_DB=$OUT/base.db
	rm -f "$GATE_BASE_DB"
	if [ -n "$MOCK" ]; then
		"$BIN" trial base --out "$GATE_BASE_DB" --mock || exit 2
	else
		"$BIN" trial base --out "$GATE_BASE_DB" --sign-in-from "$SIGNIN_DB" || exit 2
	fi
fi
[ -e "$GATE_BASE_DB" ] || { echo "$GATE_BASE_DB is missing" >&2; exit 2; }
[ -n "$MOCK" ] || "$BIN" trial signed-in --db "$GATE_BASE_DB" || exit 2

# Every process this script starts writes its pid down before anything is run
# on it, and leaves however the script leaves: a ^C, the pane dying, or a
# failure all reach this. Kills are by the pid in the
# file and never by pattern.
PIDS=$OUT/pids
mkdir -p "$PIDS/lanes" "$PIDS/slots"
teardown() {
	trap - EXIT INT TERM HUP
	local file pid data
	# The lane subshells first: one still running starts another process
	# behind the kill.
	for file in "$PIDS"/lanes/*.pid "$PIDS"/*.pid; do
		[ -e "$file" ] || continue
		pid=$(cat "$file" 2> /dev/null)
		[ -n "$pid" ] && lane_kill "$pid"
		rm -f "$file"
	done
	# And the retention rule over every lane this run made, whether it ended
	# on its own or was cut off here.
	for data in "$ROOT"/*/*/data "$ROOT"/rerun/*/*/data; do
		[ -d "$data" ] && lane_retain "$data" > /dev/null
	done
	# A lane cut off here left its box, and a clone still running when its
	# server stopped lands after the lane's own sweep.
	[ -n "$BOXLOCK" ] || return 0
	local swept made=0 destroyed=0 count
	swept=$(gate_boxes --prefix "$BOX_PREFIX" --vmids "$BOX_FIRST-$BOX_LAST") ||
		echo "gate boxes: the last sweep failed: $swept"
	echo "${swept%% *}" >> "$OUT/boxes-destroyed"
	for data in "$ROOT"/*/*/data "$ROOT"/rerun/*/*/data; do
		[ -d "$data" ] || continue
		count=$(box_count "$data")
		made=$((made + ${count:-0}))
	done
	while read -r count; do
		case "$count" in '' | *[!0-9]*) ;; *) destroyed=$((destroyed + count)) ;; esac
	done < "$OUT/boxes-destroyed"
	echo "gate boxes: $made made, $destroyed destroyed · $OUT/boxes-destroyed"
}
trap teardown EXIT
trap 'teardown; exit 130' INT
trap 'teardown; exit 143' TERM HUP

# lane runs one condition, whole, and leaves everything it started dead.
# Every kill is by the pid it wrote down: this machine runs other agents, and a
# pattern kill takes them with it. <pass> is "" on the first pass over the
# checklist and "rerun" on the second over what flipped; it is the only thing
# that differs between them, and it names the results and the lane data alike.
lane() {
	local pass=$1 file=$2 condition=$3 index=$4
	local name; name=$(basename "$file" .json)
	local at=${pass:+$pass/}$name/$condition
	local dir=$ROOT/$at data=$ROOT/$at/data
	local port=$((PORT + index)) stub=$((PORT + index + 200))
	local log=$dir/lane.log lane=${pass:+$pass.}$name.$condition
	mkdir -p "$data" "$OUT/$at"
	cp "$GATE_BASE_DB" "$data/errata-agent.db"
	# The key the base record's saved secrets are sealed with stands beside it.
	local key; key=$(dirname "$GATE_BASE_DB")/vault.key
	[ -f "$key" ] && cp -p "$key" "$data/vault.key"
	# A Google OAuth client with no grant behind it: google_connect can send a link.
	printf '%s' '{"web":{"client_id":"gate.apps.googleusercontent.com","client_secret":"gate"}}' \
		> "$data/gmail-oauth-client.json"
	case "$(seeding "$name")" in
		seed) "$BIN" trial --seed "$data" >> "$log" 2>&1 ;;
		seed-city) "$BIN" trial --seed-city "$data" >> "$log" 2>&1 ;;
		seed-memory) "$BIN" trial --seed-memory "$data" >> "$log" 2>&1 ;;
		seed-trip) "$BIN" trial --seed-trip "$data" >> "$log" 2>&1 ;;
	esac

	# A memory condition runs one writer pass on its own record and asks no
	# server, so it takes no site, no stub and no box.
	if [ "$name" = memory ]; then
		env -i HOME="$HOME" PATH="$LANE_PATH" \
			ERRATA_AGENT_MODEL=${MODEL:-gpt-5.6-terra} ERRATA_AGENT_EFFORT=${AEFFORT:-high} \
			ERRATA_AGENT_SERVICE_TIER=${TIER:-priority} \
			ERRATA_AGENT_WRITER_EFFORT=${REFFORT:-high} ERRATA_AGENT_DATA=$data \
			"$BIN" trial memory --data "$data" --file "$file" --only "$condition" \
			--out "$OUT/$at" --label "gate-$HASH" >> "$log" 2>&1 9>&- &
		local passes=$!
		echo $passes > "$PIDS/$lane.runner.pid"
		wait $passes
		echo "$at: rc=$? · $log"
		rm -f "$PIDS/$lane.runner.pid" "$PIDS/lanes/$lane.pid"
		return 0
	fi

	# A condition that reads the site gets a site. Its conditions are written
	# against :3949. The runner reads the ledger at $site and rewrites the goals
	# to the address the browser and the lane's box both reach.
	local site="" sitehost=127.0.0.1
	if [ "$name" = "testsite" ] || [ "$name" = "memory-worker" ] || [ "$name" = "contention" ] ||
		[ "$name" = "watch" ]; then
		site=http://127.0.0.1:$((SITE_PORT + index))
		ERRATA_TESTSITE_PORT=$((SITE_PORT + index)) setsid nohup "$SITEBIN" \
			> "$dir/site.log" 2>&1 < /dev/null 9>&- &
		echo $! > "$PIDS/$lane.site.pid"; await_port $((SITE_PORT + index))
	fi

	# Every send lands here and nowhere: the Twilio login rides in the record
	# copy, and TWILIO_API_URL below is what keeps it off a phone.
	setsid nohup python3 scripts/twilio-stub.py "$stub" "$dir/twilio-sent.jsonl" \
		> "$dir/stub.log" 2>&1 < /dev/null 9>&- &
	echo $! > "$PIDS/$lane.stub.pid"; await_port "$stub"

	# A lane with a box listens beyond loopback, because its box calls it.
	local host=127.0.0.1 slot="" first="" last="" boxenv=() boxed=yes
	if [ "$BOXES" = 1 ]; then
		if slot=$(take_slot); then
			first=$((BOX_FIRST + slot * BOX_SPAN))
			last=$((first + BOX_SPAN - 1))
			host=0.0.0.0
			boxenv=("${PVE[@]}" ERRATA_BOX_HOME="http://$ADDRESS:$port" ERRATA_BOX_POOL=1
				ERRATA_BOX_CEILING=2 ERRATA_BOX_PREFIX="$BOX_PREFIX$port-"
				ERRATA_BOX_VMIDS="$first-$last" ERRATA_BOX_BRIDGE_BIN="$BRIDGE")
		else
			boxed=""
			echo "$at: no lane slot came free, so the lane has no box"
			no_box "$OUT/$at" "$condition" "the lane got no slot for a box"
		fi
	fi
	[ -n "$slot" ] && sitehost=$ADDRESS
	if [ -n "$site" ]; then
		export ERRATA_TESTSITE_PUBLIC_URL=http://$sitehost:$((SITE_PORT + index))
	fi
	# The test site's account is filed under the host the goals name it by.
	python3 - "$data/errata-agent.db" "$sitehost" >> "$log" 2>&1 <<-'PYX'
		import sqlite3, sys
		db = sqlite3.connect(sys.argv[1])
		db.execute("insert or ignore into accounts (id, host, username, secret, created_at) "
		           "select id||'-gate', ?, username, secret, created_at "
		           "from accounts where host='testsite.errata.example'", (sys.argv[2],))
		db.commit()
	PYX

	# `env -i` so that only what is listed reaches the server: this machine's own
	# .env would hand a lane the owner's public address and phone number.
	local keyline=""
	if [ "${BRAVE:-1}" != 0 ]; then keyline=$(grep "^BRAVE_API_KEY=" .env); fi
	local up=""
	if [ -n "$boxed" ]; then
		env -i HOME="$HOME" TWILIO_API_URL=http://127.0.0.1:$stub $keyline \
			PATH="$LANE_PATH" ${boxenv[@]+"${boxenv[@]}"} \
			ERRATA_AGENT_MODEL=${MODEL:-gpt-5.6-terra} ERRATA_AGENT_EFFORT=${AEFFORT:-high} \
			ERRATA_AGENT_SERVICE_TIER=${TIER:-priority} \
			ERRATA_AGENT_WRITER_EFFORT=${REFFORT:-high} \
			ERRATA_AGENT_TRIAL=1 ERRATA_AGENT_PORT=$port ERRATA_AGENT_DATA=$data \
			ERRATA_AGENT_HOST=$host ERRATA_AGENT_BROWSER=${BROWSER:-local} \
			ERRATA_AGENT_TOKEN="$TOKEN" ERRATA_AGENT_PUBLIC_URL=http://127.0.0.1:$port \
			setsid nohup "$BIN" serve > "$data/server.log" 2>&1 < /dev/null 9>&- &
		echo $! > "$PIDS/$lane.server.pid"
		for _ in $(seq 1 900); do
			if curl -sf -H "Authorization: Bearer $TOKEN" \
				"http://127.0.0.1:$port/status" > /dev/null 2>&1; then up=yes; break; fi
			sleep 0.2
		done
	fi
	if [ -n "$boxed" ] && [ -z "$up" ]; then
		echo "$at: the server on :$port never answered — $data/server.log"
	fi
	if [ -n "$up" ] && [ -n "$slot" ]; then
		local address
		if address=$(await_box "$data"); then
			echo "$at: box at $address answers"
		else
			boxed=""
			echo "$at: no box answered in ${BOX_WAIT}s, so no condition ran — $data/server.log"
			no_box "$OUT/$at" "$condition" "the lane's box did not answer within ${BOX_WAIT}s"
		fi
	fi
	if [ -n "$up" ] && [ -n "$boxed" ]; then
		# Backgrounded only so that its pid is written down like every other
		# process this starts; the wait below is what the lane is.
		"$BIN" trial ${site:+--site "$site"} --server "http://127.0.0.1:$port" \
			--token "$TOKEN" --file "$file" --only "$condition" \
			--out "$OUT/$at" --wait "$(walling "$name")" \
			--label "gate-$HASH" >> "$log" 2>&1 9>&- &
		local runner=$!
		echo $runner > "$PIDS/$lane.runner.pid"
		wait $runner
		echo "$at: rc=$? · $log"
	fi
	local pidfile
	for pidfile in "$PIDS/$lane".*.pid; do
		[ -e "$pidfile" ] || continue
		lane_kill "$(cat "$pidfile" 2> /dev/null)"
		rm -f "$pidfile"
	done
	# The server is stopped, so nothing mints behind this sweep. The slot comes
	# free only when the sweep says the pool holds none of its boxes: the next
	# lane clones into the same VMIDs.
	if [ -n "$slot" ]; then
		local destroyed
		if destroyed=$(gate_boxes --prefix "$BOX_PREFIX$port-" --vmids "$first-$last" 2>> "$log"); then
			rm -f "$PIDS/slots/$slot"
		else
			destroyed="$destroyed, and a destroy failed ($log), so slot $slot ($first-$last) stays taken"
		fi
		echo "${destroyed%% *}" >> "$OUT/boxes-destroyed"
		echo "$at: boxes $(box_count "$data") made, $destroyed"
	fi
	# The lane is over, so its browser profiles are cache and nothing else.
	echo "$at: browsers $(lane_retain "$data") bytes dropped"
	rm -f "$PIDS/lanes/$lane.pid"
	return 0
}

# Every condition of every file, as `<file>\t<condition>` lines. The names are
# read out of the files themselves, which is what --only matches on.
queue=$(for file in $FILES; do
	python3 -c 'import json,sys
for c in json.load(open(sys.argv[1])): print(sys.argv[1] + "\t" + c["name"])' "$file"
done)
if [ -n "${GATE_ONLY:-}" ]; then
	queue=$(while IFS=$'\t' read -r file condition; do
		[ -n "$condition" ] || continue
		grep -qxF -- "$(basename "$file" .json)/$condition" <<< "$GATE_ONLY" &&
			printf '%s\t%s\n' "$file" "$condition"
	done <<< "$queue")
	GATE_SUMMARY=0
fi
total=$(echo "$queue" | grep -c .)
echo "prompt gate · $HASH · harness $(cat "$OUT/harness") · $BIN · $total conditions, $PARALLEL at once · out $OUT"

# run_pass <pass> — the `<file>\t<condition>` lines on its stdin, each on its
# own lane, PARALLEL at a time. INDEX only ever goes up, so the second pass
# takes ports the first has finished with rather than rebinding them.
INDEX=0
run_pass() {
	local pass=$1 file condition running=0
	while IFS=$'\t' read -r file condition; do
		[ -n "$condition" ] || continue
		INDEX=$((INDEX + 1))
		# stdin is the queue: a lane that read from it would eat the
		# conditions behind it.
		lane "$pass" "$file" "$condition" "$INDEX" < /dev/null &
		echo $! > "$PIDS/lanes/${pass:+$pass.}$(basename "$file" .json).$condition.pid"
		running=$((running + 1))
		if [ "$running" -ge "$PARALLEL" ]; then wait -n; running=$((running - 1)); fi
	done
	wait
}

run_pass "" <<< "$queue"
echo "every lane is in · $OUT"

if [ "${GATE_SUMMARY:-1}" = "0" ]; then exit 0; fi
known=()
while IFS= read -r name; do
	[ -n "$name" ] && known+=(--known "$name")
done <<< "${GATE_KNOWN:-}"
# The conditions to run again come back as `<file>/<condition>`; the queue
# turns them back into the paths GATE_FILES was given.
flipped=$("$BIN" trial gate-summary --out "$OUT" --write trials/gate.json --flipped \
	${MOCK:+--mock} ${known[@]+"${known[@]}"})
if [ -n "$flipped" ]; then
	echo "$(echo "$flipped" | grep -c .) flipped condition(s) run again · $OUT/rerun"
	run_pass rerun <<< "$(while IFS=$'\t' read -r file condition; do
		[ -n "$condition" ] || continue
		grep -qxF -- "$(basename "$file" .json)/$condition" <<< "$flipped" &&
			printf '%s\t%s\n' "$file" "$condition"
	done <<< "$queue")"
	echo "every rerun lane is in · $OUT/rerun"
fi

"$BIN" trial gate-summary --out "$OUT" --write trials/gate.json ${MOCK:+--mock} \
	$([ "${GATE_REBASELINE:-}" = 1 ] && echo --rebaseline) ${known[@]+"${known[@]}"}
