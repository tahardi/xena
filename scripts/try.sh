#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_dir=$(dirname "$script_dir")
try_dir="$repo_dir/.xena-try"
config_src="$HOME/.config/xena"
secrets_src="$HOME/.local/share/xena/secrets"
units=(
	xena-try-proxy
	xena-try-prompt
	xena-try-tokend
)

refuse() {
	echo "$*" >&2
	exit 1
}

warn() {
	echo "warning: $*" >&2
}

socket_dir() {
	[[ -n "${XDG_RUNTIME_DIR:-}" ]] || refuse "XDG_RUNTIME_DIR is not set"

	echo "$XDG_RUNTIME_DIR/xena-try"
}

teardown() {
	local unit
	for unit in "${units[@]}"; do
		systemctl --user stop "$unit" 2>/dev/null || true
	done

	rm -rf "$(socket_dir)" "$try_dir"
}

check_sources() {
	[[ -d "$config_src" ]] ||
		refuse "missing $config_src: try copies the installed config, including the age identity"
	[[ -d "$secrets_src" ]] ||
		refuse "missing $secrets_src: try copies the installed secrets, including the GitHub App key"
}

check_idle() {
	[[ ! -e "$try_dir" ]] || refuse "$try_dir exists: run make try-down first"

	local unit
	for unit in "${units[@]}"; do
		! systemctl --user is-active --quiet "$unit" ||
			refuse "$unit is running, maybe from another worktree: leave that try shell first"
	done

	[[ ! -e "$(socket_dir)" ]] || refuse "$(socket_dir) exists: leave the other try shell or run make try-down"
}

confirm_branch() {
	local branch
	branch=$(git -C "$repo_dir" rev-parse --abbrev-ref HEAD)

	echo "try runs this branch's token service unconfined, and it unlocks the real GitHub App key."
	[[ -z "$(git -C "$repo_dir" status --porcelain)" ]] ||
		refuse "$repo_dir has uncommitted changes: commit them so the listed commits are all that runs"

	echo "Commits on $branch since origin/main:"
	git -C "$repo_dir" --no-pager log --format='  %h %an: %s' origin/main..HEAD | cat -v
	echo "Files changed:"
	git -C "$repo_dir" --no-pager diff --stat origin/main...HEAD | cat -v

	local answer=""
	read -r -p "Type the branch name to confirm you reviewed these changes: " answer || true
	[[ "$answer" == "$branch" ]] || refuse "not confirmed: type $branch to run try on it"
}

build() {
	(
		cd "$repo_dir"
		mkdir -p "$try_dir/bin"
		CGO_ENABLED=0 go build \
			-trimpath \
			-ldflags "-X main.version=try" \
			-o "$try_dir/bin/" \
			./cmd/...
	)
}

patch_key() {
	local file=$1 key=$2 value=$3

	grep -qE "^[[:space:]]*$key:" "$file" || refuse "patching $file: no $key key"
	sed -i -E "s/^([[:space:]]*$key:).*/\1 $value/" "$file"
}

seed() {
	mkdir -m 700 "$try_dir/config" "$try_dir/secrets"
	cp -a "$config_src/." "$try_dir/config/"
	cp -a "$secrets_src/." "$try_dir/secrets/"

	mkdir -p "$try_dir/repo-config"
	cp "$repo_dir"/config/*.yaml "$try_dir/repo-config/"

	local vm="$try_dir/repo-config/vm.yaml"
	patch_key "$vm" bridge_address 127.0.0.1
	patch_key "$vm" vm_address 127.0.0.1
	patch_key "$vm" proxy_port 3129

	local dir
	for dir in state proxy watch vm gateway guard expose; do
		mkdir -p "$try_dir/$dir"
	done

	mkdir -p "$(socket_dir)"
	chmod 700 "$(socket_dir)"
}

environment() {
	local sockets
	sockets=$(socket_dir)

	try_env=(
		"XENA_CONFIG_DIR=$try_dir/config"
		"XENA_SECRETS_DIR=$try_dir/secrets"
		"XENA_REPO_CONFIG_DIR=$try_dir/repo-config"
		"XENA_STATE_DIR=$try_dir/state"
		"XENA_PROXY_STATE_DIR=$try_dir/proxy"
		"XENA_WATCH_STATE_DIR=$try_dir/watch"
		"XENA_VM_DIR=$try_dir/vm"
		"XENA_GATEWAY_LOG_DIR=$try_dir/gateway"
		"XENA_GUARD_RUN_DIR=$try_dir/guard"
		"XENA_EXPOSE_STATE_DIR=$try_dir/expose"
		"XENA_CUT_MARKER=$try_dir/cut"
		"XENA_PROMPT_SOCKET=$sockets/prompt.sock"
		"XENA_TOKEND_SOCKET=$sockets/tokend.sock"
		"XENA_PROMPT_SOCKET_GROUP=-"
		"XENA_TOKEND_SOCKET_GROUP=-"
		"XENA_TOKEND_UNIT=xena-try-tokend.service"
	)
}

start_unit() {
	local unit=$1 binary=$2

	systemd-run \
		--user \
		--unit="$unit" \
		--collect \
		--property=UMask=0077 \
		--setenv=PATH="/usr/bin:/bin:$HOME/.cargo/bin" \
		"${try_env[@]/#/--setenv=}" \
		"$try_dir/bin/$binary"
}

wait_for_proxy() {
	local socket
	socket="$(socket_dir)/tokend.sock"

	local _
	for _ in {1..100}; do
		[[ -e "$socket" ]] && return 0
		sleep 0.1
	done

	journalctl --user -u xena-try-proxy -n 20 --no-pager >&2 || true
	refuse "xena-try-proxy did not create $socket within 10 seconds"
}

start() {
	start_unit xena-try-proxy xena-proxy
	wait_for_proxy
	start_unit xena-try-prompt xena-prompt
	start_unit xena-try-tokend xena-tokend
}

open_shell() {
	echo "Running from $try_dir:"

	local unit
	for unit in "${units[@]}"; do
		echo "  $unit: journalctl --user -u $unit"
	done

	warn "the try token service runs outside tokend.slice and its AppArmor profile: no egress fence, no file confinement"

	env \
		"${try_env[@]}" \
		PATH="$try_dir/bin:$PATH" \
		XENA_TRY=1 \
		"${SHELL:-/bin/bash}"
}

end_reason() {
	local deadline=$1

	if [[ ! -e "$repo_dir/.git" ]]; then
		echo "the worktree is gone"
		return 0
	fi

	case $(cd "$repo_dir" && timeout 30 gh pr view --json state --jq .state 2>/dev/null) in
	MERGED)
		echo "the PR is merged"
		return 0
		;;
	CLOSED)
		echo "the PR is closed"
		return 0
		;;
	esac

	if ((SECONDS >= deadline)); then
		echo "it hit the ${XENA_TRY_MAX_SECONDS:-86400} second limit"
		return 0
	fi

	return 1
}

watch_end() {
	local deadline=$((SECONDS + ${XENA_TRY_MAX_SECONDS:-86400})) reason nap=""
	trap 'kill "$nap" 2>/dev/null; exit 0' TERM

	while true; do
		sleep "${XENA_TRY_POLL_SECONDS:-60}" &
		nap=$!
		wait "$nap"
		if ! kill -0 "$$" 2>/dev/null; then
			reason="the try script was killed"
			break
		fi
		if reason=$(end_reason "$deadline"); then
			break
		fi
	done

	trap - TERM
	echo "ending try: $reason; leave this shell" >&2
	teardown
}

run() {
	check_sources
	check_idle
	confirm_branch

	watcher=""
	trap 'kill "$watcher" 2>/dev/null || true; teardown' EXIT
	build
	seed
	environment
	start
	watch_end >/dev/null &
	watcher=$!
	open_shell
}

case "${1:-run}" in
run)
	run
	;;
down)
	teardown
	;;
*)
	refuse "usage: $0 [run|down]"
	;;
esac
