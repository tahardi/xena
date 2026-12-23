#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
exercise_sh="$script_dir/trace_exercise.sh"
failures=0

write_fake() {
	local name=$1

	cat >"$work/fakebin/$name" <<'EOF'
#!/usr/bin/env bash
echo "$(basename "$0") $*" >>"$FAKE_LOG"
EOF
	cat >>"$work/fakebin/$name"
	chmod +x "$work/fakebin/$name"
}

write_fakes() {
	mkdir -p "$work/fakebin"

	write_fake xena-tokend </dev/null

	write_fake mountpoint <<'EOF'
[[ -n "${FAKE_MOUNTED:-}" ]]
EOF

	write_fake systemctl <<'EOF'
if [[ -n "${FAKE_SYSTEMCTL_FAIL:-}" && " $* " == *" $FAKE_SYSTEMCTL_FAIL "* ]]; then
	exit 1
fi
EOF

	write_fake virsh <<'EOF'
if [[ " $* " == *" list "* ]]; then
	[[ -z "${FAKE_LIST_FAIL:-}" ]] || exit 1
	[[ -z "${FAKE_VM_STATE:-}" ]] || echo xena-dev
	exit 0
fi
if [[ -z "${FAKE_VM_STATE:-}" ]]; then
	exit 1
fi
echo "$FAKE_VM_STATE"
EOF

	write_fake ip <<'EOF'
if [[ "$1 $2" == "netns exec" ]]; then
	if [[ "${*: -1}" == http://* ]]; then
		printf "000 200"
	else
		printf "200 200"
	fi
fi
EOF

	write_fake journalctl <<'EOF'
echo "pushed token"
EOF
}

start_vault() {
	python3 -I - "$work/vault.sock" "$work/vault" "$work/vault-calls" <<'PY' &
import json
import os
import socket
import sys

path, root, calls = sys.argv[1:4]
server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
server.bind(path)
server.listen(1)
conn, _ = server.accept()
reader = conn.makefile("r")
with open(calls, "w") as log:
    for line in reader:
        req = json.loads(line)
        params = req.get("params", {})
        args = params.get("arguments", {})
        raw = "raw" if args.get("raw") else None
        log.write(" ".join(filter(None, [req["method"], params.get("name"), args.get("path"), args.get("mode"), raw])) + "\n")
        log.flush()
        refused = args.get("path", "").startswith("Journal/")
        if params.get("name") == "write_note" and not refused:
            os.makedirs(os.path.dirname(os.path.join(root, args["path"])), exist_ok=True)
            open(os.path.join(root, args["path"]), "a").write(args["content"])
        result = {"isError": refused}
        if params.get("name") == "search":
            hits = [{"path": "Projects/xena-trace.md"}]
            if not os.environ.get("FAKE_SEARCH_ONLY_TRACE"):
                hits.append({"path": "Projects/Xena/Plan.md"})
            result["content"] = [{"type": "text", "text": json.dumps(hits)}]
        if params.get("name") == "recall":
            context = {"hookSpecificOutput": {"hookEventName": "UserPromptSubmit", "additionalContext": "x"}}
            result["content"] = [{"type": "text", "text": json.dumps(context)}]
        conn.sendall((json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": result}) + "\n").encode())
PY
	vault_pid=$!

	local tries=0
	until [[ -S "$work/vault.sock" ]]; do
		tries=$((tries + 1))
		[[ $tries -lt 50 ]] || return 1
		sleep 0.1
	done
}

setup() {
	work=$(mktemp -d)
	export FAKE_LOG="$work/fake.log"
	: >"$FAKE_LOG"
	vault_pid=

	write_fakes

	mkdir -p "$work/config" "$work/proxy" "$work/watch" "$work/vault/Projects"
	printf '%s\n' \
		'version: 1' \
		'name: xena-dev' \
		'network:' \
		'  bridge: xena0' \
		'  bridge_address: 192.168.150.1' \
		'  vm_address: 192.168.150.10' \
		'  prefix: 24' \
		'proxy_port: 3128' \
		'prompt_timeout_seconds: 60' \
		'claude_code_version: "2.1.314"' \
		'scratch:' \
		'  address: 192.168.150.11' >"$work/config/vm.yaml"
	printf '%s\n' 'version: 1' 'hosts:' '  - host: "*.githubusercontent.com"' '  - host: api.anthropic.com' \
		'  - host: archive.ubuntu.com' '    ports: [80, 443]' >"$work/config/allowlist.yaml"
	mkdir -p "$work/user-config"
	echo "abc123 complain" >"$work/trace-mode"
	echo "hosts: [github.com]" >"$work/proxy/overlay.yaml"
	echo '{"rule":"old"}' >"$work/watch/alerts-$(date -u '+%Y-%m-%d').jsonl"
	touch "$work/prompt.sock"
}

teardown() {
	if [[ -n "$vault_pid" ]]; then
		kill "$vault_pid" 2>/dev/null || true
		wait "$vault_pid" 2>/dev/null || true
	fi
	rm -rf "$work"
}

run_exercise() {
	SUDO="" \
		XENA_REPO_CONFIG_DIR="$work/config" \
		XENA_TRACE_MARKER="$work/trace-mode" \
		XENA_CONFIG_DIR="$work/user-config" \
		XENA_WATCH_STATE_DIR="$work/watch" \
		XENA_PROXY_STATE_DIR="$work/proxy" \
		XENA_VAULT_SOCKET="$work/vault.sock" \
		XENA_VAULT_ROOT="$work/vault" \
		XENA_SNAPSHOT_DIR="$work/snapshots" \
		XENA_PROMPT_SOCKET="$work/prompt.sock" \
		XENA_TRACE_SETTLE=0 \
		XENA_TRACE_TOKEND_WAIT=0 \
		PATH="$work/fakebin:$PATH" \
		"$exercise_sh"
}

fail() {
	echo "  $*" >&2
	return 1
}

assert_log() {
	grep -qxF -- "$1" "$FAKE_LOG" || fail "log missing line: $1"
}

line_of() {
	grep -nxF -- "$2" "$1" | head -n 1 | cut -d: -f1
}

assert_before() {
	local file=$1 first=$2 second=$3 a b

	a=$(line_of "$file" "$first")
	b=$(line_of "$file" "$second")
	[[ -n "$a" && -n "$b" && $a -lt $b ]] || fail "'$first' is not before '$second'"
}

assert_refused() {
	local want=$1 err

	if err=$(run_exercise 2>&1 >/dev/null); then
		fail "exercise succeeded, want refusal"
	fi
	[[ "$err" == *"$want"* ]] || fail "stderr '$err' does not contain '$want'"

	! grep -q '^systemctl\|^ip' "$FAKE_LOG" || fail "touched a unit or network after refusing"
}

test_exercise_refuses_without_trace_install() {
	rm "$work/trace-mode"

	assert_refused "refusing exercise: no trace install, run make trace first"
}

test_exercise_refuses_running_vm() {
	FAKE_VM_STATE=running assert_refused "refusing exercise: vm xena-dev is running, stop it first"
}

test_exercise_refuses_unreadable_vm_state() {
	FAKE_LIST_FAIL=1 assert_refused "refusing exercise: cannot read vm state from libvirt"
}

test_exercise_refuses_existing_trace_note() {
	echo "mine" >"$work/vault/Projects/xena-trace.md"

	assert_refused "already exists"
	[[ "$(cat "$work/vault/Projects/xena-trace.md")" == mine ]] || fail "existing note changed"
}

test_exercise_restarts_every_unit() {
	start_vault

	run_exercise >/dev/null

	assert_log "systemctl restart xena-nftables.service xena-proxy.service"
	assert_log "systemctl --user restart xena-prompt.service xena-vault.service"
	! grep -q 'restart xena-tokend' "$FAKE_LOG" || fail "restarted the token service the install already started"
	assert_log "systemctl start xena-tokend-fence@$(id -u).service"
	assert_log "systemctl --user start xena-audit.service"
	assert_log "systemctl --user start xena-memory-sync.service"
}

test_exercise_announces_before_each_touch_and_dialog() {
	start_vault

	run_exercise >"$work/out"

	assert_before "$work/out" ">> click Allow once in the Xena dialog for example.com" "proxy example.com: proxy 200, site 200"
	assert_before "$work/out" ">> click Deny in the Xena dialog for example.net" "proxy example.net: proxy 200, site 200, want proxy 403"
	assert_before "$work/out" \
		">> click Allow always in the Xena dialog for example.org, then touch your YubiKey when it blinks" \
		"proxy example.org: proxy 200, site 200"
	assert_before "$work/out" \
		">> do not click the Xena dialog for www.example.com; it closes by itself after 60 seconds" \
		"proxy www.example.com: proxy 200, site 200, want proxy 403"
	assert_before "$work/out" \
		">> touch your YubiKey when it blinks: the token dry run mints and revokes one token" \
		">> exercise done"
	assert_log "xena-tokend --dry-run"
}

test_exercise_sends_plain_http_through_the_proxy() {
	start_vault

	run_exercise >"$work/out"

	grep -qF -- "--proxy http://192.168.150.1:3128 http://archive.ubuntu.com/" "$FAKE_LOG" || fail "plain http not sent"
	assert_before "$work/out" \
		">> proxy: plain http to archive.ubuntu.com is on the allowlist, so no dialog appears" \
		"proxy archive.ubuntu.com: proxy 000, site 200"
}

test_exercise_skips_backup_without_drive() {
	start_vault

	run_exercise >"$work/out"

	grep -qxF ">> untraced: xena-backup, because the backup drive is not mounted" "$work/out" || fail "skip not said"
	! grep -q 'xena-backup.service' "$FAKE_LOG" || fail "backup ran without a drive"
}

test_exercise_says_display_is_untraced() {
	start_vault

	run_exercise >"$work/out"

	grep -qxF ">> untraced: xena-display, because the exercise runs with the VM stopped; open xena display by hand to trace it" \
		"$work/out" || fail "display skip not said"
}

test_exercise_runs_backup_with_drive() {
	start_vault
	echo "mount: /media/test/xena-backup" >"$work/user-config/backup.yaml"

	FAKE_MOUNTED=1 run_exercise >"$work/out"

	assert_log "systemctl --user start xena-backup.service"
	grep -qxF ">> running a backup to /media/test/xena-backup" "$work/out" || fail "backup not announced"
}

test_exercise_waits_for_the_prompt_socket() {
	start_vault
	rm "$work/prompt.sock"

	run_exercise >"$work/out"

	grep -qxF "proxy prompt socket $work/prompt.sock never appeared, see the report" "$work/out" ||
		fail "missing prompt socket not reported"
}

test_exercise_uses_a_trace_session_without_maple() {
	start_vault

	run_exercise >"$work/out"

	grep -qxF ">> no Maple session, so the note snapshot uses a trace session" "$work/out" || fail "trace session not used"
	[[ ! -e "$work/snapshots/session" ]] || fail "trace session left behind"
	[[ ! -e "$work/snapshots/xena-trace" ]] || fail "trace snapshots left behind"
}

test_exercise_keeps_the_maple_session() {
	start_vault
	mkdir -p "$work/snapshots"
	echo "maple-1" >"$work/snapshots/session"

	run_exercise >/dev/null

	[[ "$(cat "$work/snapshots/session")" == maple-1 ]] || fail "Maple session changed"
}

test_exercise_drives_proxy_as_the_vm() {
	start_vault

	run_exercise >/dev/null

	assert_log "ip link add xena-trace0 type veth peer name xena-trace1 netns xena-trace"
	assert_log "ip link set xena-trace0 master xena0 up"
	assert_log "ip -n xena-trace addr add 192.168.150.10/24 dev xena-trace1"
	grep -qF -- "--proxy http://192.168.150.1:3128 https://example.org/" "$FAKE_LOG" || fail "proxy not used"
	grep -qF -- "--max-time 90" "$FAKE_LOG" || fail "curl gives up before the prompt times out"
	[[ $(grep -c 'https://example.org/' "$FAKE_LOG") -eq 2 ]] || fail "saved rule not reused"
	assert_log "ip netns del xena-trace"
}

test_exercise_restores_overlay_and_alerts() {
	start_vault

	run_exercise >/dev/null

	[[ "$(cat "$work/proxy/overlay.yaml")" == "hosts: [github.com]" ]] || fail "overlay not restored"
	[[ ! -e "$work/proxy/overlay.yaml.xena-trace" ]] || fail "overlay backup left behind"
	[[ "$(cat "$work/watch/alerts-$(date -u '+%Y-%m-%d').jsonl")" == '{"rule":"old"}' ]] ||
		fail "trace alerts left behind"
	[[ ! -e "$work/vault/Projects/xena-trace.md" ]] || fail "trace note left behind"
	assert_before "$FAKE_LOG" "systemctl --user start xena-memory-sync.service" "systemctl restart xena-proxy.service"
}

test_exercise_calls_every_vault_tool() {
	local want

	start_vault
	want=$(printf '%s\n' \
		initialize \
		tools/list \
		"tools/call search" \
		"tools/call write_note Projects/xena-trace.md" \
		"tools/call write_note Projects/xena-trace.md overwrite" \
		"tools/call write_note Projects/xena-trace.md append" \
		"tools/call get_note Projects/xena-trace.md raw" \
		"tools/call get_note Projects/Xena/Plan.md" \
		"tools/call write_note Journal/xena-trace.md" \
		"tools/call recall" \
		"tools/call recall_reset")

	run_exercise >"$work/out"

	[[ "$(cat "$work/vault-calls")" == "$want" ]] || fail "vault calls: $(cat "$work/vault-calls")"
	grep -qxF "vault write_note Journal/xena-trace.md: refused" "$work/out" || fail "journal write not refused"
	grep -qE '^vault recall: ok, excerpts in [0-9]+\.[0-9] seconds$' "$work/out" || fail "recall not timed"
}

test_exercise_skips_the_search_read_without_another_note() {
	local want

	FAKE_SEARCH_ONLY_TRACE=1 start_vault
	want=$(printf '%s\n' \
		initialize \
		tools/list \
		"tools/call search" \
		"tools/call write_note Projects/xena-trace.md" \
		"tools/call write_note Projects/xena-trace.md overwrite" \
		"tools/call write_note Projects/xena-trace.md append" \
		"tools/call get_note Projects/xena-trace.md raw" \
		"tools/call write_note Journal/xena-trace.md" \
		"tools/call recall" \
		"tools/call recall_reset")

	run_exercise >"$work/out"

	[[ "$(cat "$work/vault-calls")" == "$want" ]] || fail "vault calls: $(cat "$work/vault-calls")"
	grep -qxF "vault get_note: skipped, search found no note" "$work/out" || fail "missing skipped line"
}

test_exercise_cuts_then_resumes() {
	start_vault

	run_exercise >/dev/null

	assert_before "$FAKE_LOG" "systemctl start xena-cut.service" "systemctl start xena-resume.service"
	[[ $(grep -c '^systemctl restart xena-nftables.service$' "$FAKE_LOG") -eq 1 ]] || fail "cut not reapplied"
	assert_before "$FAKE_LOG" "systemctl start xena-cut.service" "systemctl restart xena-nftables.service"
}

test_exercise_says_how_to_resume_when_resume_fails() {
	local err

	start_vault

	if err=$(FAKE_SYSTEMCTL_FAIL=xena-resume.service run_exercise 2>&1 >/dev/null); then
		fail "exercise succeeded, want failure"
	fi
	[[ "$err" == *"run sudo systemctl start xena-resume.service"* ]] || fail "stderr '$err' has no resume hint"
}

run_test() {
	local name=$1

	setup

	local status=0
	set +e
	(
		set -e
		"$name"
	)
	status=$?
	set -e

	if [[ $status -eq 0 ]]; then
		echo "PASS $name"
	else
		echo "FAIL $name"
		failures=$((failures + 1))
	fi
	teardown
}

tests=(
	test_exercise_refuses_without_trace_install
	test_exercise_refuses_running_vm
	test_exercise_refuses_unreadable_vm_state
	test_exercise_refuses_existing_trace_note
	test_exercise_restarts_every_unit
	test_exercise_announces_before_each_touch_and_dialog
	test_exercise_sends_plain_http_through_the_proxy
	test_exercise_skips_backup_without_drive
	test_exercise_says_display_is_untraced
	test_exercise_runs_backup_with_drive
	test_exercise_waits_for_the_prompt_socket
	test_exercise_uses_a_trace_session_without_maple
	test_exercise_keeps_the_maple_session
	test_exercise_drives_proxy_as_the_vm
	test_exercise_restores_overlay_and_alerts
	test_exercise_calls_every_vault_tool
	test_exercise_skips_the_search_read_without_another_note
	test_exercise_cuts_then_resumes
	test_exercise_says_how_to_resume_when_resume_fails
)

for t in "${tests[@]}"; do
	run_test "$t"
done

if [[ $failures -gt 0 ]]; then
	echo "$failures test(s) failed"
	exit 1
fi
