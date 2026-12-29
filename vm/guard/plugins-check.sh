#!/usr/bin/env bash
set -uo pipefail

/usr/bin/python3 /usr/local/share/dotclaude/scripts/check_plugins.py \
	--allowlist /usr/local/share/dotclaude/plugins.yaml \
	--scope vm || true
