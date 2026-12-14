#!/bin/sh
# Fails when a tracked file holds a string that must not be published.
# The strings are extended regular expressions, one per line, in
# .oss-check-patterns at the root. That file is not tracked, because it holds
# the strings themselves. Without it only the key-shaped check runs.
# Copyright lines are exempt, because they name the copyright holder.
set -eu
cd "$(dirname "$0")/.."
if [ -s .oss-check-patterns ]; then
	if hits=$(git grep -nIE -f .oss-check-patterns -- . | grep -vE 'Copyright (\(c\) )?[0-9]{4} '); then
		printf '%s\n' "$hits" >&2
		echo "oss-check: the lines above hold a string that must not be published" >&2
		exit 1
	fi
else
	echo "oss-check: no .oss-check-patterns file, so only keys are checked"
fi
if hits=$(git grep -nIE '(sk-[A-Za-z0-9]{32,}|AC[0-9a-f]{32}|gh[opsu]_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{35}|-----BEGIN [A-Z ]*PRIVATE KEY)' -- . | grep -vE 'AC0{20,}[0-9]+'); then
	printf '%s\n' "$hits" >&2
	echo "oss-check: the lines above look like a key" >&2
	exit 1
fi
echo "oss-check: clean"
