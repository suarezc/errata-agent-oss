#!/usr/bin/env bash
# Start the server with .env read into the environment. The binary does not
# read .env itself. This script never prints the environment, because .env
# holds keys, and it builds nothing: `make serve` builds and then runs it.
set -euo pipefail

cd "$(dirname "$0")/.."

if [ -f .env ]; then
	set -a
	# shellcheck disable=SC1091  # .env is data on the box, not in the tree.
	. ./.env
	set +a
fi

# Defaults for what neither .env nor the caller's environment set. The
# browser has no default: with ERRATA_AGENT_BROWSER unset the server runs
# with no browser and says so when it starts.
: "${ERRATA_AGENT_PORT:=3839}"
: "${ERRATA_AGENT_DATA:=data}"
export ERRATA_AGENT_PORT ERRATA_AGENT_DATA

# node and npx: the Playwright MCP server is a node process this box starts.
export PATH="$HOME/.local/bin:$PATH"

exec ./out/errata-agent serve "$@"
