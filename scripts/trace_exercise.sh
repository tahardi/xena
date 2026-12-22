#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
sudo_cmd=${SUDO-sudo}
vm_name=${XENA_VM_NAME:-xena-dev}
repo_config=${XENA_REPO_CONFIG_DIR:-/usr/local/share/xena/config}
user_config=${XENA_CONFIG_DIR:-$HOME/.config/xena}
trace_marker=${XENA_TRACE_MARKER:-/var/lib/xena/trace-mode}
watch_dir=${XENA_WATCH_STATE_DIR:-/var/lib/xena-watch}
proxy_state=${XENA_PROXY_STATE_DIR:-/var/lib/xena-proxy}
vault_socket=${XENA_VAULT_SOCKET:-${XENA_STATE_DIR:-$HOME/.local/state/xena}/vault.sock}
vault_root=${XENA_VAULT_ROOT:-$HOME/Documents/obsidian-vault-tech}
snapshot_dir=${XENA_SNAPSHOT_DIR:-$HOME/.config/maple/snapshots}
prompt_socket=${XENA_PROMPT_SOCKET:-/run/xena-proxy/prompt.sock}
settle=${XENA_TRACE_SETTLE:-15}
tokend_wait=${XENA_TRACE_TOKEND_WAIT:-180}
netns=xena-trace
trace_note=Projects/xena-trace.md

# shellcheck source-path=SCRIPTDIR
source "$script_dir/vm_config.sh"

netns_made=
overlay_saved=
alerts_file=
alerts_size=
note_made=
session_made=

refuse() {
	echo "$*" >&2
	exit 1
}

say() {
	echo ">> $*"
}

as_root() {
	if [[ -n "$sudo_cmd" ]]; then
		"$sudo_cmd" "$@"
	else
		"$@"
	fi
}

cleanup() {
	if [[ -n "$alerts_file" ]]; then
		if [[ "$alerts_size" == none ]]; then
			as_root rm -f "$alerts_file"
		else
			as_root truncate -s "$alerts_size" "$alerts_file"
		fi
		systemctl --user restart xena-prompt.service || echo "restarting xena-prompt failed" >&2
	fi

	if [[ -n "$netns_made" ]]; then
		as_root ip netns del "$netns" || echo "removing network namespace $netns failed" >&2
	fi

	if [[ -n "$overlay_saved" ]]; then
		if [[ "$overlay_saved" == none ]]; then
			as_root rm -f "$proxy_state/overlay.yaml"
		else
			as_root cp -p "$proxy_state/overlay.yaml.xena-trace" "$proxy_state/overlay.yaml"
			as_root rm -f "$proxy_state/overlay.yaml.xena-trace"
		fi
		as_root systemctl restart xena-proxy.service || echo "restarting xena-proxy failed" >&2
	fi

	if [[ -n "$note_made" ]]; then
		rm -f "$vault_root/$trace_note"
	fi

	if [[ -n "$session_made" ]]; then
		rm -f "$snapshot_dir/session"
		rm -rf "${snapshot_dir:?}/xena-trace"
	fi
}

check_ready() {
	local names state

	if [[ ! -f "$trace_marker" ]]; then
		refuse "refusing exercise: no trace install, run make trace first"
	fi

	if [[ -e "$vault_root/$trace_note" ]]; then
		refuse "refusing exercise: $vault_root/$trace_note already exists"
	fi

	if ! names=$(virsh -r -c qemu:///system list --all --name 2>/dev/null); then
		refuse "refusing exercise: cannot read vm state from libvirt"
	fi

	if ! grep -qxF "$vm_name" <<<"$names"; then
		return 0
	fi

	if ! state=$(virsh -r -c qemu:///system domstate "$vm_name" 2>/dev/null); then
		refuse "refusing exercise: cannot read vm state from libvirt"
	fi

	if [[ "$state" != "shut off" ]]; then
		refuse "refusing exercise: vm $vm_name is $state, stop it first"
	fi
}

start_units() {
	say "restarting every Xena unit"
	as_root systemctl restart xena-nftables.service xena-proxy.service
	wait_for_prompt_socket
	systemctl --user restart xena-prompt.service xena-vault.service
	sleep "$settle"

	systemctl start "xena-tokend-fence@$(id -u).service"
	systemctl --user start xena-audit.service || echo "xena-audit failed, see the report"
	systemctl --user start xena-memory-sync.service || echo "xena-memory-sync failed, see the report"

	run_backup
}

run_backup() {
	local mount

	mount=$(sed -n 's/^mount: *//p' "$user_config/backup.yaml" 2>/dev/null || true)
	if [[ -z "$mount" ]] || ! mountpoint -q "$mount"; then
		say "untraced: xena-backup, because the backup drive is not mounted"
		return
	fi

	say "running a backup to $mount"
	systemctl --user start xena-backup.service || echo "xena-backup failed, see the report"
}

wait_for_prompt_socket() {
	local waited=0

	until [[ -e "$prompt_socket" ]]; do
		if [[ $waited -ge $settle ]]; then
			echo "proxy prompt socket $prompt_socket never appeared, see the report"
			return
		fi
		sleep 1
		waited=$((waited + 1))
	done
}

raise_alerts() {
	local now

	now=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
	alerts_file="$watch_dir/alerts-$(date -u '+%Y-%m-%d').jsonl"
	alerts_size=$(stat -c %s "$alerts_file" 2>/dev/null || echo none)

	say "two Xena alert notifications appear, one normal and one critical; no click needed"
	as_root install -d -m 0755 "$watch_dir"
	printf '%s\n' \
		"{\"time\":\"$now\",\"rule\":\"xena-trace-normal\",\"severity\":\"medium\",\"guard\":false,\"entries\":[]}" \
		"{\"time\":\"$now\",\"rule\":\"xena-trace-critical\",\"severity\":\"high\",\"guard\":false,\"entries\":[]}" |
		as_root tee -a "$alerts_file" >/dev/null
	sleep "$settle"
}

vm_curl() {
	local host=$1 want=$2 scheme=${3:-https} code connect site

	code=$(as_root ip netns exec "$netns" \
		setpriv \
		--reuid="$(id -u)" \
		--regid="$(id -g)" \
		--init-groups \
		curl \
		--silent \
		--output /dev/null \
		--write-out '%{http_connect} %{http_code}' \
		--max-time "$curl_time" \
		--proxy "http://$bridge_address:$port" \
		"$scheme://$host/") || true
	read -r connect site <<<"${code:-000 000}"
	if [[ "$connect" == "$want" ]]; then
		echo "proxy $host: proxy $connect, site $site"
	else
		echo "proxy $host: proxy $connect, site $site, want proxy $want"
	fi
}

drive_proxy() {
	local values bridge vm_address prefix timeout allowed plain

	values=$(read_vm_config "$repo_config/vm.yaml") || exit 1
	read -r _ bridge vm_address port bridge_address prefix _ <<<"$values"
	timeout=$(sed -n 's/^prompt_timeout_seconds: *\([0-9]*\)$/\1/p' "$repo_config/vm.yaml")
	curl_time=$((${timeout:-60} + 30))
	allowed=$(sed -n 's/^  - host: \([a-z0-9.-]*\)$/\1/p' "$repo_config/allowlist.yaml" | head -n 1)
	plain=$(python3 -I - "$repo_config/allowlist.yaml" <<'PY2'
import sys

import yaml

with open(sys.argv[1]) as f:
    hosts = yaml.safe_load(f).get("hosts", [])

for rule in hosts:
    if "*" not in rule["host"] and 80 in rule.get("ports", []):
        print(rule["host"])
        break
PY2
)

	if as_root test -f "$proxy_state/overlay.yaml"; then
		as_root cp -p "$proxy_state/overlay.yaml" "$proxy_state/overlay.yaml.xena-trace"
		overlay_saved=yes
	else
		overlay_saved=none
	fi

	as_root ip netns del "$netns" 2>/dev/null || true
	as_root ip netns add "$netns"
	netns_made=yes
	as_root ip link add xena-trace0 type veth peer name xena-trace1 netns "$netns"
	as_root ip link set xena-trace0 master "$bridge" up
	as_root ip -n "$netns" addr add "$vm_address/$prefix" dev xena-trace1
	as_root ip -n "$netns" link set xena-trace1 up

	say "proxy: $allowed is on the allowlist, so no dialog appears"
	vm_curl "$allowed" 200

	if [[ -n "$plain" ]]; then
		say "proxy: plain http to $plain is on the allowlist, so no dialog appears"
		vm_curl "$plain" 000 http
	else
		say "untraced: plain http forwarding, because no allowlisted host allows port 80"
	fi

	say "click Allow once in the Xena dialog for example.com"
	vm_curl example.com 200

	say "click Deny in the Xena dialog for example.net"
	vm_curl example.net 403

	say "click Allow always in the Xena dialog for example.org, then touch your YubiKey when it blinks"
	vm_curl example.org 200

	say "proxy: example.org again, the saved rule answers, so no dialog appears"
	vm_curl example.org 200

	say "do not click the Xena dialog for www.example.com; it closes by itself after ${timeout:-60} seconds"
	vm_curl www.example.com 403
}

wait_for_token() {
	local since waited=0

	since=$(date -r "$trace_marker" '+%Y-%m-%d %H:%M:%S')

	say "waiting for the token service to mint a token"
	until journalctl --user -u xena-tokend.service --since "$since" -o cat --no-pager |
		grep -qE 'pushed token|pushing token|minting token'; do
		if [[ $waited -ge $tokend_wait ]]; then
			echo "token service minted nothing in $tokend_wait seconds, see the report"
			return
		fi
		sleep 5
		waited=$((waited + 5))
	done

	say "touch your YubiKey when it blinks: the token dry run mints and revokes one token"
	xena-tokend --dry-run || echo "token dry run failed, see the report"
}

drive_vault() {
	if [[ ! -s "$snapshot_dir/session" ]]; then
		say "no Maple session, so the note snapshot uses a trace session"
		mkdir -p "$snapshot_dir"
		echo xena-trace >"$snapshot_dir/session"
		session_made=yes
	fi

	note_made=yes
	python3 -I - "$vault_socket" "$trace_note" <<'PY'
import json
import socket
import sys
import time

path, note = sys.argv[1], sys.argv[2]
calls = [
    ("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "xena-trace"}}),
    ("tools/list", {}),
    ("tools/call", {"name": "search", "arguments": {"query": "xena"}}),
    ("tools/call", {"name": "write_note", "arguments": {"path": note, "content": "trace\n"}}),
    ("tools/call", {"name": "write_note", "arguments": {"path": note, "content": "trace\n", "mode": "overwrite"}}),
    ("tools/call", {"name": "write_note", "arguments": {"path": note, "content": "more\n", "mode": "append"}}),
    ("tools/call", {"name": "get_note", "arguments": {"path": note, "raw": True}}),
    ("tools/call", {"name": "get_note", "arguments": {"path": None}}),
    ("tools/call", {"name": "write_note", "arguments": {"path": "Journal/xena-trace.md", "content": "trace\n"}}),
    (
        "tools/call",
        {"name": "recall", "arguments": {"prompt": "how does the xena vault gateway work", "session_id": "xena-trace"}},
    ),
    ("tools/call", {"name": "recall_reset", "arguments": {"session_id": "xena-trace"}}),
]

try:
    conn = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    conn.connect(path)
except OSError as err:
    print(f"vault: connecting to {path} failed: {err}")
    sys.exit(0)

reader = conn.makefile("r")
found = None
for number, (method, params) in enumerate(calls, 1):
    if params.get("arguments", {}).get("path", "") is None:
        if found is None:
            print("vault get_note: skipped, search found no note")
            continue
        params["arguments"]["path"] = found
    started = time.monotonic()
    conn.sendall((json.dumps({"jsonrpc": "2.0", "id": number, "method": method, "params": params}) + "\n").encode())
    reply = json.loads(reader.readline() or "{}")
    took = time.monotonic() - started
    if params.get("name") == "search" and not reply.get("result", {}).get("isError"):
        try:
            hits = json.loads(reply["result"]["content"][0]["text"])
            found = next((hit["path"] for hit in hits if hit["path"] != note), None)
        except (KeyError, IndexError, TypeError, ValueError):
            found = None
    label = method if method != "tools/call" else f"{params['name']} {params['arguments'].get('path', '')}".strip()
    if "error" in reply:
        print(f"vault {label}: error {reply['error'].get('message')}")
    elif reply.get("result", {}).get("isError"):
        print(f"vault {label}: refused")
    elif params.get("name") == "recall":
        text = (reply.get("result", {}).get("content") or [{}])[0].get("text", "")
        added = "excerpts" if "additionalContext" in text else "nothing"
        print(f"vault recall: ok, {added} in {took:.1f} seconds")
    else:
        print(f"vault {label}: ok")
PY
}

cut_and_resume() {
	say "cutting the VM network, reapplying the cut, then resuming"
	as_root systemctl start xena-cut.service
	as_root systemctl restart xena-nftables.service
	if ! as_root systemctl start xena-resume.service; then
		refuse "resuming failed: run sudo systemctl start xena-resume.service"
	fi
}

main() {
	check_ready
	trap cleanup EXIT

	start_units
	raise_alerts
	drive_proxy
	wait_for_token
	drive_vault
	cut_and_resume

	say "untraced: xena-display, because the exercise runs with the VM stopped; open xena display by hand to trace it"
	say "untraced: Xena ships no libvirt qemu hook, so there is nothing to define"
	say "exercise done"
}

main "$@"
