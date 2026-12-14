#!/usr/bin/env bash
# One condition of an ablation, end to end.
#
#   run_condition.sh [--browser kernel|local] <label> <binary> <agent-port> \
#     <site-public-url> <site-local-url> <trial-file>
#
# A condition is one build of the agent, run against one copy of the test
# site, on a private server over a copy of the database — so that nothing it
# does reaches the main server, the owner's WhatsApp, or anybody else's
# ledger. It leaves a directory of trial records behind, and those records are
# the whole of what the comparison is read off:
#
#   errata-agent metrics --trials $OUT
#   errata-agent metrics --trials $OUT --compare "A,B"
#
# Everything it writes goes under $ABLATION_DIR (default ./data/ablation),
# which is inside the gitignored data directory.
set -euo pipefail

# --browser is the only flag, and all it does is set the private server's
# ERRATA_AGENT_BROWSER. `kernel` is a hosted Chromium billed per active second
# and capped at a handful at a time; `local` is a headful Chromium on this
# machine, free and uncapped, driven by the same Playwright MCP sidecar over the
# same CDP endpoint. A local condition needs Xvfb, x11vnc, websockify and
# Playwright's Chromium here, and it needs no tunnel: the browser and the site
# are on the same machine, so <site-public-url> may be <site-local-url>.
BROWSER=${BROWSER:-kernel}
while [ $# -gt 0 ]; do
  case $1 in
    --browser) BROWSER=$2; shift 2 ;;
    --browser=*) BROWSER=${1#--browser=}; shift ;;
    *) break ;;
  esac
done

if [ $# -lt 6 ]; then
  sed -n '2,13p' "$0" >&2
  exit 2
fi

LABEL=$1          # what this condition is called, on every record
BIN=$2            # the errata-agent binary this condition is of
PORT=$3           # the private server's port — not 3839, which is the main server's
PUBLIC=$4         # where the *browser* can reach the site (a quick tunnel)
SITE=$5           # where *this* box can reach the same site — the ledger's address
TRIALS=$6         # the trials file, ×N by triple.py

ROOT=${ABLATION_DIR:-data/ablation}
SOURCE_DB=${SOURCE_DB:-data/errata-agent.db}
TOKEN=${ERRATA_AGENT_TOKEN:-$(od -An -N16 -tx1 /dev/urandom | tr -d " \n")}
WAIT=${WAIT:-15m}
WORKER=${ERRATA_AGENT_WORKER_MODEL:-}

DATA=$ROOT/data-$LABEL
OUT=$ROOT/records-$LABEL
mkdir -p "$DATA" "$OUT"

# A copy of the database, with the owner's channels taken out of it. A private
# server on a live copy would text the owner about every proposal a condition
# raises.
python3 - "$SOURCE_DB" "$DATA/errata-agent.db" <<'PY'
import sqlite3, sys
source = sqlite3.connect(sys.argv[1])
copy = sqlite3.connect(sys.argv[2])
source.backup(copy)
copy.execute("DELETE FROM settings WHERE key LIKE 'whatsapp.%'")
copy.commit()
PY

# The key the copy's saved secrets are sealed with stands beside the source.
SOURCE_KEY=$(dirname "$SOURCE_DB")/vault.key
[ -f "$SOURCE_KEY" ] && cp -p "$SOURCE_KEY" "$DATA/vault.key"

# The last task in the copy. Everything after it is this condition's, and the
# accepting below touches nothing else.
BASE=$(sqlite3 "$DATA/errata-agent.db" \
  "SELECT COALESCE(MAX(CAST(SUBSTR(id, 2) AS INTEGER)), 0) FROM tasks")

if [ -f .env ]; then set -a; . ./.env; set +a; fi
export ERRATA_AGENT_PUBLIC_URL= TWILIO_ACCOUNT_SID= TWILIO_AUTH_TOKEN=
[ -n "$WORKER" ] && export ERRATA_AGENT_WORKER_MODEL=$WORKER

ERRATA_AGENT_PORT=$PORT ERRATA_AGENT_DATA=$DATA ERRATA_AGENT_HOST=127.0.0.1 \
  ERRATA_AGENT_BROWSER=$BROWSER ERRATA_AGENT_TOKEN=$TOKEN \
  nohup "$BIN" serve > "$DATA/server.log" 2>&1 &
SERVER=$!
trap 'kill $SERVER $ACCEPTER 2>/dev/null || true' EXIT
sleep 6

AGENT=http://127.0.0.1:$PORT
AUTH="Authorization: Bearer $TOKEN"
echo "$LABEL on :$PORT · $BROWSER browser · site $SITE → $PUBLIC · tasks after t$BASE"
curl -sf -H "$AUTH" "$AGENT/status" | head -c 200; echo

# The acceptance, scripted. Every proposal in a run is a press on our own test
# site — no money and nobody else's account — so a person sitting at the page
# for twelve runs is a person, not a control. It accepts only tasks created
# after the copy was taken, and only on this private server.
( while kill -0 $SERVER 2>/dev/null; do
    for TASK in $(sqlite3 "$DATA/errata-agent.db" \
        "SELECT DISTINCT task_id FROM proposals WHERE status = 'pending'
           AND CAST(SUBSTR(task_id, 2) AS INTEGER) > $BASE" 2>/dev/null); do
      echo "$(date +%H:%M:%S) accept $TASK"
      curl -s -X POST -H "$AUTH" -H 'Content-Type: application/json' -d '{}' \
        "$AGENT/tasks/$TASK/accept-all" > /dev/null
    done
    sleep 2
  done ) > "$ROOT/accept-$LABEL.log" 2>&1 &
ACCEPTER=$!

ERRATA_TESTSITE_PUBLIC_URL=$PUBLIC "$BIN" trial \
  --server "$AGENT" --token "$TOKEN" --file "$TRIALS" --out "$OUT" \
  --site "$SITE" --wait "$WAIT" --label "$LABEL"

echo "$LABEL done · records in $OUT"
