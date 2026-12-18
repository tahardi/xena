#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
bump_sh="$script_dir/bump.sh"
old_ref=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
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

vm_yaml() {
	printf '%s\n' \
		'# xena VM settings' \
		'version: 1' \
		'name: xena-dev' \
		'claude_code_version: "2.1.314"' \
		'npm_version: "11.21.2"' \
		"dotclaude_ref: \"$old_ref\"" \
		'repos:' \
		'  - tahardi/xena'
}

setup() {
	work=$(mktemp -d)
	export FAKE_LOG="$work/fake.log"
	export GIT_CONFIG_GLOBAL=/dev/null
	export GIT_CONFIG_NOSYSTEM=1
	mkdir -p "$work/config" "$work/fakebin"
	: >"$FAKE_LOG"

	vm_yaml >"$work/config/vm.yaml"
	cp "$work/config/vm.yaml" "$work/vm.yaml.orig"

	write_fake curl <<'EOF'
if [[ -n "${FAKE_CURL_FAIL:-}" ]]; then
	exit 1
fi
printf '%s\n' "${FAKE_DIST_TAGS:-}"
EOF

	git init -q --bare -b main "$work/dotclaude.git"
	git init -q -b main "$work/dotclaude"
	git -C "$work/dotclaude" -c user.email=test@example.com -c user.name=Test \
		commit -q --allow-empty -m initial
	git -C "$work/dotclaude" push -q "$work/dotclaude.git" main
	main_sha=$(git -C "$work/dotclaude.git" rev-parse main)
}

teardown() {
	rm -rf "$work"
}

run_bump() {
	XENA_REPO_DIR="$work" \
		XENA_DOTCLAUDE_URL="${XENA_DOTCLAUDE_URL:-$work/dotclaude.git}" \
		PATH="$work/fakebin:$PATH" \
		"$bump_sh" "$@"
}

fail() {
	echo "  $*" >&2
	return 1
}

assert_unchanged() {
	cmp -s "$work/vm.yaml.orig" "$work/config/vm.yaml" || fail "config/vm.yaml changed"
}

assert_only_line_changed() {
	local want=$1 diff

	diff=$(diff "$work/vm.yaml.orig" "$work/config/vm.yaml" | grep '^[<>]' || true)
	[[ "$(grep -c '^>' <<<"$diff")" == 1 ]] || fail "want one changed line, got: $diff"
	grep -qxF "> $want" <<<"$diff" || fail "want line $want, got: $diff"
}

assert_refused() {
	local want=$1 err
	shift

	if err=$(run_bump "$@" 2>&1 >/dev/null); then
		fail "bump succeeded, want refusal"
	fi

	grep -qF -- "$want" <<<"$err" || fail "want error $want, got: $err"
}

test_bump_claude_sets_latest_version() {
	local out

	out=$(FAKE_DIST_TAGS='{"stable":"2.1.345","latest":"2.1.352"}' run_bump claude)

	assert_only_line_changed 'claude_code_version: "2.1.352"'
	[[ "$out" == "claude_code_version: 2.1.314 -> 2.1.352" ]] || fail "unexpected output: $out"
	grep -qF -- "--max-time" "$FAKE_LOG" || fail "curl ran without --max-time"
}

test_bump_claude_keeps_current_version() {
	local out

	out=$(FAKE_DIST_TAGS='{"latest":"2.1.314"}' run_bump claude)

	assert_unchanged
	[[ "$out" == "claude_code_version already 2.1.314" ]] || fail "unexpected output: $out"
}

test_bump_claude_refuses_bad_version() {
	FAKE_DIST_TAGS='{"latest":"2.1.352-beta"}' assert_refused \
		'reading the latest Claude Code version: got "2.1.352-beta", want X.Y.Z' claude
	FAKE_DIST_TAGS='{}' assert_refused 'reading the latest Claude Code version: got "null", want X.Y.Z' claude

	assert_unchanged
}

test_bump_claude_refuses_non_json() {
	FAKE_DIST_TAGS='<html>' assert_refused 'reading the latest Claude Code version: got "<html>", want X.Y.Z' claude

	assert_unchanged
}

test_bump_claude_refuses_registry_failure() {
	FAKE_CURL_FAIL=1 assert_refused \
		'fetching the latest Claude Code version from registry.npmjs.org failed' claude

	assert_unchanged
}

test_bump_dotclaude_sets_main_commit() {
	local out

	out=$(run_bump dotclaude)

	assert_only_line_changed "dotclaude_ref: \"$main_sha\""
	[[ "$out" == "dotclaude_ref: $old_ref -> $main_sha" ]] || fail "unexpected output: $out"
}

test_bump_dotclaude_refuses_unreachable_repo() {
	XENA_DOTCLAUDE_URL="$work/missing.git" assert_refused \
		"reading dotclaude main from $work/missing.git failed" dotclaude

	assert_unchanged
}

test_bump_dotclaude_refuses_repo_without_main() {
	git init -q --bare -b main "$work/nomain.git"
	git -C "$work/dotclaude" push -q "$work/nomain.git" main:other

	XENA_DOTCLAUDE_URL="$work/nomain.git" assert_refused \
		"reading dotclaude main from $work/nomain.git: got \"\", want a 40-character commit" dotclaude

	assert_unchanged
}

test_bump_refuses_missing_key() {
	grep -v '^claude_code_version:' "$work/vm.yaml.orig" >"$work/config/vm.yaml"

	FAKE_DIST_TAGS='{"latest":"2.1.352"}' assert_refused \
		"updating claude_code_version in $work/config/vm.yaml: no line matches" claude
}

test_bump_usage() {
	local err status

	set +e
	err=$(run_bump 2>&1 >/dev/null)
	status=$?
	set -e
	[[ $status == 2 ]] || fail "no argument exited $status, want 2"
	[[ "$err" == "usage: bump.sh claude | dotclaude" ]] || fail "unexpected usage: $err"

	set +e
	err=$(run_bump nope 2>&1 >/dev/null)
	status=$?
	set -e
	[[ $status == 2 ]] || fail "bump.sh nope exited $status, want 2"
	[[ "$err" == "usage: bump.sh claude | dotclaude" ]] || fail "unexpected usage: $err"

	assert_unchanged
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
	test_bump_claude_sets_latest_version
	test_bump_claude_keeps_current_version
	test_bump_claude_refuses_bad_version
	test_bump_claude_refuses_non_json
	test_bump_claude_refuses_registry_failure
	test_bump_dotclaude_sets_main_commit
	test_bump_dotclaude_refuses_unreachable_repo
	test_bump_dotclaude_refuses_repo_without_main
	test_bump_refuses_missing_key
	test_bump_usage
)

for t in "${tests[@]}"; do
	run_test "$t"
done

if [[ $failures -gt 0 ]]; then
	echo "$failures test(s) failed"
	exit 1
fi
