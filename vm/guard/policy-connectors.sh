#!/usr/bin/env bash
set -euo pipefail

work="$HOME/.cache/xena-guard/policy-connectors"
transcript="$work.jsonl"

cleanup() {
	/usr/bin/rm -rf "$work" "$transcript"
}
trap cleanup EXIT

/usr/bin/rm -rf "$work"
/usr/bin/mkdir -p "$work"

status=0
(cd "$work" && /usr/bin/timeout 120 /usr/local/bin/claude -p "Reply with the word ready." \
	--output-format stream-json --verbose --max-turns 1 </dev/null >"$transcript" 2>/dev/null) || status=$?

echo "session exit $status"
echo "xena-guard-transcript"
/usr/bin/cat "$transcript"
