#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
try_src="$script_dir/try.sh"
real_home=$HOME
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

	write_fake go </dev/null
	write_fake journalctl </dev/null

	write_fake gh <<'EOF'
[[ -z "${FAKE_PR_FAIL:-}" ]] || exit 1
echo "${FAKE_PR_STATE:-OPEN}"
EOF

	write_fake systemctl <<'EOF'
if [[ "$2" == is-active ]]; then
	[[ " ${FAKE_ACTIVE:-} " == *" $4 "* ]]
fi
EOF

	write_fake systemd-run <<'EOF'
if [[ -n "${FAKE_RUN_FAIL:-}" ]]; then
	exit 1
fi

if [[ " $* " == *" --unit=xena-try-proxy "* ]]; then
	: >"$XDG_RUNTIME_DIR/xena-try/tokend.sock"
fi
EOF
}

setup() {
	work=$(mktemp -d)
	repo="$work/repo"
	home="$work/home"
	runtime="$work/run"
	try_dir="$repo/.xena-try"
	export FAKE_LOG="$work/fake.log"
	export GIT_CONFIG_GLOBAL=/dev/null
	export GIT_CONFIG_NOSYSTEM=1
	export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.com
	export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.com
	: >"$FAKE_LOG"

	write_fakes

	mkdir -p "$repo/scripts" "$repo/config" "$runtime"
	cp "$try_src" "$repo/scripts/try.sh"
	printf '%s\n' \
		"network:" \
		"  bridge_address: 192.168.150.1" \
		"  vm_address: 192.168.150.10" \
		"proxy_port: 3128" >"$repo/config/vm.yaml"
	echo "hosts: []" >"$repo/config/allowlist.yaml"

	mkdir -p "$home/.config/xena" "$home/.local/share/xena/secrets"
	echo "identity" >"$home/.config/xena/age.txt"
	echo "encrypted" >"$home/.local/share/xena/secrets/github-app.age"

	git -C "$repo" init -q -b main
	git -C "$repo" add .
	git -C "$repo" commit -q -m initial
	git -C "$repo" update-ref refs/remotes/origin/main HEAD
	git -C "$repo" checkout -q -b try-branch
	echo "package main" >"$repo/token.go"
	git -C "$repo" add token.go
	git -C "$repo" commit -q -m "Change the token service"
}

teardown() {
	rm -rf "$work"
}

run_try() {
	HOME="$home" \
		XDG_RUNTIME_DIR="$runtime" \
		SHELL="${TRY_SHELL:-/bin/true}" \
		PATH="$work/fakebin:$PATH" \
		"$repo/scripts/try.sh" "$@" <<<"${TRY_CONFIRM-try-branch}"
}

fail() {
	echo "  $*" >&2
	return 1
}

assert_file() {
	[[ -f "$1" ]] || fail "missing file $1"
}

assert_absent() {
	[[ ! -e "$1" ]] || fail "unexpected $1"
}

assert_log() {
	grep -qxF -- "$1" "$FAKE_LOG" || fail "log missing line: $1"
}

assert_refused() {
	local want=$1 err
	shift

	if err=$(run_try "$@" 2>&1 >/dev/null); then
		fail "try succeeded, want refusal"
	fi
	[[ "$err" == *"$want"* ]] || fail "stderr '$err' does not contain '$want'"

	! grep -q '^systemd-run' "$FAKE_LOG" || fail "started a unit after refusing"
}

assert_nothing_stopped() {
	! grep -q '^systemctl --user stop' "$FAKE_LOG" || fail "stopped a unit after refusing"
}

test_try_refuses_missing_config() {
	rm -rf "$home/.config/xena"

	assert_refused "$home/.config/xena"
}

test_try_refuses_missing_secrets() {
	rm -rf "$home/.local/share/xena/secrets"

	assert_refused "$home/.local/share/xena/secrets"
}

test_try_copies_trees_and_patches_vm_config() {
	local before
	before=$(cat "$repo/config/vm.yaml")
	TRY_SHELL="$work/snapshot"
	printf '#!/usr/bin/env bash\ncp -a %q %q\n' "$try_dir" "$work/seen" >"$TRY_SHELL"
	chmod +x "$TRY_SHELL"

	run_try >/dev/null

	assert_file "$work/seen/config/age.txt"
	assert_file "$work/seen/secrets/github-app.age"
	assert_file "$work/seen/repo-config/allowlist.yaml"
	grep -qx '  bridge_address: 127.0.0.1' "$work/seen/repo-config/vm.yaml" || fail "bridge address not patched"
	grep -qx '  vm_address: 127.0.0.1' "$work/seen/repo-config/vm.yaml" || fail "vm address not patched"
	grep -qx 'proxy_port: 3129' "$work/seen/repo-config/vm.yaml" || fail "proxy port not patched"
	[[ "$(cat "$repo/config/vm.yaml")" == "$before" ]] || fail "worktree vm.yaml changed"
}

test_try_refuses_unpatchable_vm_config() {
	echo "name: xena-dev" >"$repo/config/vm.yaml"
	git -C "$repo" commit -q -am "Drop the vm keys"

	assert_refused "bridge_address"
}

test_try_refuses_vm_config_missing_one_key() {
	sed -i '/proxy_port/d' "$repo/config/vm.yaml"
	git -C "$repo" commit -q -am "Drop the proxy port"

	assert_refused "proxy_port"
}

test_try_refuses_existing_tree() {
	mkdir -p "$try_dir/bin"

	assert_refused "make try-down"

	[[ -d "$try_dir/bin" ]] || fail "existing tree removed"
}

test_try_refuses_running_unit() {
	export FAKE_ACTIVE=xena-try-tokend

	assert_refused "xena-try-tokend"
	assert_nothing_stopped
}

test_try_refuses_existing_socket_dir() {
	mkdir -p "$runtime/xena-try"

	assert_refused "$runtime/xena-try"
	assert_nothing_stopped

	[[ -d "$runtime/xena-try" ]] || fail "existing socket directory removed"
}

test_try_refuses_wrong_branch_name() {
	TRY_CONFIRM=main

	assert_refused "try-branch"

	assert_nothing_stopped
	assert_absent "$try_dir"
}

test_try_refuses_without_confirmation() {
	TRY_CONFIRM=""

	assert_refused "try-branch"
}

test_try_lists_branch_commits_and_files() {
	local out
	out=$(run_try 2>/dev/null)

	[[ "$out" == *"Change the token service"* ]] || fail "output does not list the branch commit"
	[[ "$out" == *"token.go"* ]] || fail "output does not list the changed file"
	[[ "$out" != *"initial"* ]] || fail "output lists a commit already on main"
}

test_try_refuses_uncommitted_changes() {
	echo "package main" >"$repo/extra.go"

	assert_refused "uncommitted"

	assert_absent "$try_dir"
}

test_try_shows_control_characters_in_commits() {
	git -C "$repo" commit -q --allow-empty -m $'Hide \e[8mthis'

	local out
	out=$(run_try 2>/dev/null)

	[[ "$out" != *$'\e'* ]] || fail "output holds a raw escape character"
	[[ "$out" == *'^['* ]] || fail "output does not show the escape as text"
}

test_try_refuses_unknown_subcommand() {
	assert_refused "usage:" bogus
}

test_try_starts_three_units_proxy_first() {
	run_try >/dev/null

	local units
	units=$(grep '^systemd-run' "$FAKE_LOG" | grep -o -- '--unit=[a-z-]*' | tr '\n' ' ')
	[[ "$units" == "--unit=xena-try-proxy --unit=xena-try-prompt --unit=xena-try-tokend " ]] ||
		fail "units started in order '$units'"

	local missing
	missing=$(grep '^systemd-run' "$FAKE_LOG" | grep -vc -- ' --collect ' || true)
	[[ "$missing" -eq 0 ]] || fail "$missing systemd-run calls lack --collect"

	missing=$(grep '^systemd-run' "$FAKE_LOG" | grep -vc -- " --setenv=PATH=/usr/bin:/bin:$home/.cargo/bin " || true)
	[[ "$missing" -eq 0 ]] || fail "$missing systemd-run calls lack the service PATH"

	missing=$(grep '^systemd-run' "$FAKE_LOG" | grep -vc -- ' --property=UMask=0077 ' || true)
	[[ "$missing" -eq 0 ]] || fail "$missing systemd-run calls lack UMask=0077"
}

test_try_shell_gets_the_try_environment() {
	TRY_SHELL="$work/record"
	printf '#!/usr/bin/env bash\nenv >%q\n' "$work/shell.env" >"$TRY_SHELL"
	chmod +x "$TRY_SHELL"

	run_try >/dev/null 2>&1

	local got="$work/shell.env"
	grep -q "^PATH=$try_dir/bin:" "$got" || fail "shell PATH does not start with the try bin"
	grep -qx 'XENA_TRY=1' "$got" || fail "shell lacks XENA_TRY=1"
	grep -qx "XENA_CONFIG_DIR=$try_dir/config" "$got" || fail "shell lacks XENA_CONFIG_DIR"
	grep -qx "XENA_TOKEND_SOCKET=$runtime/xena-try/tokend.sock" "$got" || fail "shell lacks XENA_TOKEND_SOCKET"
	grep -qx 'XENA_TOKEND_UNIT=xena-try-tokend.service' "$got" || fail "shell lacks XENA_TOKEND_UNIT"
}

test_try_tears_down_after_a_failed_start() {
	export FAKE_RUN_FAIL=1

	if run_try >/dev/null 2>&1; then
		fail "try succeeded, want the start to fail"
	fi

	assert_log "systemctl --user stop xena-try-proxy"
	assert_absent "$try_dir"
	assert_absent "$runtime/xena-try"
}

test_try_points_every_variable_inside_the_tree() {
	run_try >/dev/null

	local values value
	values=$(grep '^systemd-run' "$FAKE_LOG" | grep -o -- '--setenv=[^ ]*' | grep -v -- '^--setenv=PATH=' | cut -d= -f3-)
	[[ -n "$values" ]] || fail "no --setenv flags recorded"

	while IFS= read -r value; do
		case "$value" in
		/*)
			[[ "$value" == "$work"/* ]] || fail "$value is outside the try tree"
			;;
		esac
		[[ "$value" != "$real_home"* ]] || fail "$value points at the real home"
		[[ "$value" != /var/lib* && "$value" != /run/xena-proxy* && "$value" != /usr/local/share/xena* ]] ||
			fail "$value points at an installed path"
	done <<<"$values"
}

test_try_down_stops_units_and_removes_dirs() {
	mkdir -p "$try_dir/bin" "$runtime/xena-try"

	run_try down >/dev/null

	assert_log "systemctl --user stop xena-try-proxy"
	assert_log "systemctl --user stop xena-try-prompt"
	assert_log "systemctl --user stop xena-try-tokend"
	assert_absent "$try_dir"
	assert_absent "$runtime/xena-try"
}

test_try_tears_down_after_a_failed_shell() {
	TRY_SHELL=/bin/false

	if run_try >/dev/null 2>&1; then
		fail "try succeeded, want the shell's failure"
	fi

	assert_log "systemctl --user stop xena-try-tokend"
	assert_absent "$try_dir"
	assert_absent "$runtime/xena-try"
}

write_after_shell() {
	local prelude=$1 nap=$2
	TRY_SHELL="$work/after-shell"
	printf "#!/usr/bin/env bash\n%s\nsleep %s\n[[ ! -d \"\$XENA_STATE_DIR\" ]] || : >%q\n" \
		"$prelude" "$nap" "$work/after" >"$TRY_SHELL"
	chmod +x "$TRY_SHELL"
}

assert_try_ends() {
	local reason=$1 err
	err=$(XENA_TRY_POLL_SECONDS=0.1 run_try 2>&1 >/dev/null) || true

	[[ "$err" == *"ending try: $reason; leave this shell"* ]] || fail "stderr '$err' does not say it ended: $reason"
	assert_log "systemctl --user stop xena-try-tokend"
	assert_absent "$work/after"
}

test_try_ends_once_the_pr_closes() {
	local state reason
	for state in MERGED CLOSED; do
		reason="the PR is ${state,,}"
		: >"$FAKE_LOG"
		rm -f "$work/after"
		write_after_shell : 2

		FAKE_PR_STATE=$state assert_try_ends "$reason"
	done
}

test_try_ends_once_the_worktree_is_gone() {
	write_after_shell "rm -rf $(printf %q "$repo/.git")" 2

	assert_try_ends "the worktree is gone"
}

test_try_ends_after_max_seconds() {
	write_after_shell : 2

	XENA_TRY_MAX_SECONDS=1 assert_try_ends "it hit the 1 second limit"
}

test_try_keeps_running_while_the_pr_is_open() {
	local fail err
	for fail in "" 1; do
		rm -f "$work/after"
		write_after_shell : 1

		err=$(FAKE_PR_FAIL=$fail XENA_TRY_POLL_SECONDS=0.1 run_try 2>&1 >/dev/null)

		assert_file "$work/after"
		[[ "$err" != *"ending try"* ]] || fail "try ended while the PR was open (gh failing: ${fail:-no})"
	done
}

test_try_ends_once_try_is_killed() {
	TRY_SHELL="$work/kill-shell"
	cat >"$TRY_SHELL" <<'EOF'
#!/usr/bin/env bash
kill -9 "$PPID"
EOF
	chmod +x "$TRY_SHELL"

	XENA_TRY_POLL_SECONDS=0.1 run_try >/dev/null 2>"$work/err" || true
	sleep 1

	assert_log "systemctl --user stop xena-try-tokend"
	grep -q 'ending try: the try script was killed; leave this shell' "$work/err" ||
		fail "the watcher did not end the try after try.sh was killed"
	assert_absent "$try_dir"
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
	test_try_refuses_missing_config
	test_try_refuses_missing_secrets
	test_try_copies_trees_and_patches_vm_config
	test_try_refuses_unpatchable_vm_config
	test_try_refuses_vm_config_missing_one_key
	test_try_refuses_existing_tree
	test_try_refuses_running_unit
	test_try_refuses_existing_socket_dir
	test_try_refuses_wrong_branch_name
	test_try_refuses_without_confirmation
	test_try_lists_branch_commits_and_files
	test_try_refuses_uncommitted_changes
	test_try_shows_control_characters_in_commits
	test_try_refuses_unknown_subcommand
	test_try_starts_three_units_proxy_first
	test_try_shell_gets_the_try_environment
	test_try_points_every_variable_inside_the_tree
	test_try_down_stops_units_and_removes_dirs
	test_try_tears_down_after_a_failed_shell
	test_try_tears_down_after_a_failed_start
	test_try_ends_once_the_pr_closes
	test_try_ends_once_the_worktree_is_gone
	test_try_ends_after_max_seconds
	test_try_keeps_running_while_the_pr_is_open
	test_try_ends_once_try_is_killed
)

for t in "${tests[@]}"; do
	run_test "$t"
done

if [[ $failures -gt 0 ]]; then
	echo "$failures test(s) failed"
	exit 1
fi
