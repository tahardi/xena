#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_dir=${XENA_REPO_DIR:-$(dirname "$script_dir")}
destdir=${DESTDIR:-}
sudo_cmd=${SUDO-sudo}
signers=${XENA_ALLOWED_SIGNERS:-$HOME/.config/xena/allowed_signers}
vault_cache=${XENA_VAULT_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/xena/vault}
vault_model=fastembed_cache/models--qdrant--all-MiniLM-L6-v2-onnx
user=$(id -un)
vm_name=${XENA_VM_NAME:-xena-dev}
trace_marker=/var/lib/xena/trace-mode
trace_mode=
apparmor_flags=()

# shellcheck source-path=SCRIPTDIR
source "$script_dir/vm_config.sh"

binaries=(
	xena
	xena-proxy
	xena-prompt
	xena-tokend
	xena-vault
	xena-watch
)

system_units=(
	xena-nftables.service
	xena-proxy.service
	xena-watch.service
	xena-cut.service
	xena-resume.service
	xena-expose@.service
	xena-unexpose@.service
	xena-tokend-fence@.service
)
installed_system_units=()
installed_user_units=()

refuse() {
	echo "$*" >&2
	exit 1
}

warn() {
	echo "warning: $*" >&2
}

as_root() {
	if [[ -n "$sudo_cmd" ]]; then
		"$sudo_cmd" "$@"
	else
		"$@"
	fi
}

is_system_unit() {
	local name=$1 unit

	for unit in "${system_units[@]}"; do
		if [[ "$unit" == "$name" ]]; then
			return 0
		fi
	done

	return 1
}

check_not_root() {
	if [[ $(id -u) -eq 0 ]]; then
		refuse "refusing install: run as your user, not root"
	fi
}

check_not_cut() {
	if [[ -e "$destdir/var/lib/xena/cut" ]]; then
		refuse "refusing install: vm network is cut, run xena resume first"
	fi
}

check_setfacl() {
	if ! setfacl --version >/dev/null 2>&1; then
		refuse "refusing install: setfacl not found, install the acl package"
	fi
}

resolve_tag() {
	local tag=$1

	if [[ -n "$tag" && "$tag" != v* ]]; then
		refuse "refusing tag $tag: not a v* tag"
	fi

	git -C "$repo_dir" fetch -q --tags origin main

	if [[ -z "$tag" ]]; then
		tag=$(git -C "$repo_dir" tag --merged origin/main --list 'v*' --sort=v:refname | tail -n 1)

		if [[ -z "$tag" ]]; then
			refuse "cannot locate tag for version latest"
		fi
	fi

	if ! git -C "$repo_dir" rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
		refuse "cannot locate tag for version $tag"
	fi

	echo "$tag"
}

verify_tag() {
	local tag=$1

	if ! git -C "$repo_dir" \
		-c gpg.format=ssh \
		-c gpg.ssh.allowedSignersFile="$signers" \
		verify-tag "refs/tags/$tag" >/dev/null 2>&1; then
		refuse "refusing tag $tag: signature not valid"
	fi

	if ! git -C "$repo_dir" cat-file tag "refs/tags/$tag" | grep -qxF "tag $tag"; then
		refuse "refusing tag $tag: signed as a different tag"
	fi

	if ! git -C "$repo_dir" merge-base --is-ancestor "refs/tags/$tag^{commit}" origin/main; then
		refuse "refusing tag $tag: not reachable from origin/main"
	fi
}

build() {
	local ref=$1 version=$2

	git -C "$repo_dir" archive "$ref" | tar -x -C "$build_dir"
	(
		cd "$build_dir"
		export GOWORK=off GOFLAGS="" GOENV=off GOTOOLCHAIN=local
		go mod verify
		mkdir -p vm/agent
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
			-trimpath \
			-buildvcs=false \
			-o vm/agent/xena-agent \
			./cmd/xena-agent
		CGO_ENABLED=0 go build \
			-trimpath \
			-ldflags "-X main.version=$version" \
			-o "$build_dir/bin/" \
			./cmd/...
		CGO_ENABLED=0 go build \
			-modfile=modfiles/gitleaks/go.mod \
			-trimpath \
			-o "$build_dir/lib/" \
			github.com/zricethezav/gitleaks/v8
	)
}

render_vm_config() {
	local values bridge vm_address port bridge_address prefix scratch_address file left files=()

	values=$(read_vm_config "$build_dir/config/vm.yaml") || exit 1
	read -r _ bridge vm_address port bridge_address prefix scratch_address _ <<<"$values"

	for file in deploy/nftables/xena.nft deploy/libvirt/xena-net.xml deploy/systemd/xena-proxy.service; do
		if [[ -f "$build_dir/$file" ]]; then
			files+=("$file")
		fi
	done

	if [[ ${#files[@]} -eq 0 ]]; then
		return
	fi

	(
		cd "$build_dir"
		sed -i \
			-e "s/@BRIDGE@/$bridge/g" \
			-e "s/@BRIDGE_ADDRESS@/$bridge_address/g" \
			-e "s/@VM_ADDRESS@/$vm_address/g" \
			-e "s/@SCRATCH_ADDRESS@/$scratch_address/g" \
			-e "s/@PREFIX@/$prefix/g" \
			-e "s/@PROXY_PORT@/$port/g" \
			"${files[@]}"
	)

	for file in "${files[@]}"; do
		left=$(grep -oE '@[A-Z_]+@' "$build_dir/$file" | head -n 1 || true)

		if [[ -n "$left" ]]; then
			refuse "rendering $file: $left has no value"
		fi
	done
}

install_file() {
	local mode=$1 src=$2 dst=$3

	if [[ -f "$src" ]]; then
		as_root install -D -m "$mode" "$src" "$destdir$dst"
	fi
}

install_hook() {
	local src=$1 dst="$destdir/etc/libvirt/hooks/qemu"

	if [[ ! -f "$src" ]]; then
		return
	fi

	if [[ -f "$dst" && ! -e "$dst.pre-xena" ]] && ! cmp -s "$src" "$dst"; then
		as_root cp -p "$dst" "$dst.pre-xena"
	fi

	install_file 0755 "$src" /etc/libvirt/hooks/qemu
}

remove_stale_units() {
	local src=$1 unit name

	for unit in "$destdir"/etc/systemd/system/xena* "$destdir"/etc/systemd/user/xena*; do
		name=$(basename "$unit")

		if [[ ! -f "$unit" || -f "$src/$name" ]]; then
			continue
		fi

		if [[ "$unit" == "$destdir/etc/systemd/system/"* ]]; then
			as_root systemctl disable --now "$name" || warn "disabling $name failed"
		else
			systemctl --user disable --now "$name" || warn "disabling $name failed"
		fi

		as_root rm -rf "$unit" "$unit.d"
	done
}

install_files() {
	local src=$build_dir file name

	for name in "${binaries[@]}"; do
		install_file 0755 "$src/bin/$name" "/usr/local/bin/$name"
	done

	for file in "$src"/config/*.yaml; do
		install_file 0644 "$file" "/usr/local/share/xena/config/$(basename "$file")"
	done

	install_file 0755 "$src/lib/gitleaks" /usr/local/lib/xena/gitleaks
	install_file 0644 "$src/deploy/nftables/xena.nft" /etc/nftables.d/xena.nft
	install_file 0644 "$src/deploy/polkit/50-xena.rules" /usr/share/polkit-1/rules.d/50-xena.rules
	install_file 0644 "$src/deploy/sysusers/xena.conf" /etc/sysusers.d/xena.conf
	install_file 0644 "$src/deploy/journald/xena.conf" /etc/systemd/journald.conf.d/xena.conf
	install_file 0644 "$src/deploy/libvirt/xena-net.xml" /usr/local/share/xena/libvirt/xena-net.xml

	install_hook "$src/deploy/libvirt/hooks/qemu"
	remove_stale_units "$src/deploy/systemd"

	for file in "$src"/deploy/systemd/*; do
		if [[ ! -f "$file" ]]; then
			continue
		fi

		name=$(basename "$file")

		if is_system_unit "$name"; then
			install_file 0644 "$file" "/etc/systemd/system/$name"
			if grep -q '^\[Install\]' "$file"; then
				installed_system_units+=("$name")
			fi
		else
			install_file 0644 "$file" "/etc/systemd/user/$name"
			if grep -q '^\[Install\]' "$file"; then
				installed_user_units+=("$name")
			fi
		fi
	done
}

install_apparmor() {
	local file profile

	for profile in "$destdir"/etc/apparmor.d/{usr.local.bin.,}xena*; do
		if [[ ! -f "$profile" || -f "$build_dir/deploy/apparmor/$(basename "$profile")" ]]; then
			continue
		fi

		as_root apparmor_parser -R "$profile" ||
			warn "unloading apparmor profile $(basename "$profile") failed"
		as_root rm -f "$profile"
	done

	for file in "$build_dir"/deploy/apparmor/*; do
		if [[ ! -f "$file" ]]; then
			continue
		fi

		profile=/etc/apparmor.d/$(basename "$file")
		install_file 0644 "$file" "$profile"
		as_root apparmor_parser -r "${apparmor_flags[@]}" "$destdir$profile"
	done
}

create_users() {
	if [[ -f "$destdir/etc/sysusers.d/xena.conf" ]]; then
		as_root systemd-sysusers "$destdir/etc/sysusers.d/xena.conf"
	fi
}

make_dir() {
	local mode=$1 owner=$2 path=$3

	as_root install -d -m "$mode" "$destdir$path"
	if [[ "$owner" != "root" ]]; then
		as_root chown "$owner" "$destdir$path"
	fi
}

create_dirs() {
	make_dir 0711 "$user" /var/lib/xena-vm
	make_dir 2750 "$user:xena-watch" /var/lib/xena-desktop
	make_dir 0755 root /var/lib/xena-expose
	make_dir 0755 root /var/lib/xena
	make_dir 0750 xena-proxy:xena-proxy /var/lib/xena-proxy

	as_root runuser -u xena-proxy -- setfacl -R -m "u:$user:rX" "$destdir/var/lib/xena-proxy"
	as_root runuser -u xena-proxy -- setfacl -m "d:u:$user:rx" "$destdir/var/lib/xena-proxy"

	printf 'd /run/xena-guard 0750 %s xena-watch -\n' "$user" >"$build_dir/xena-guard.conf"
	install_file 0644 "$build_dir/xena-guard.conf" /etc/tmpfiles.d/xena-guard.conf
	as_root systemd-tmpfiles --create "$destdir/etc/tmpfiles.d/xena-guard.conf"
}

seed_vault_model() {
	if [[ -d "$vault_cache/$vault_model" ]]; then
		return 0
	fi

	install -d -m 0700 "$vault_cache"

	if ! (unset HF_HUB_OFFLINE && TMPDIR="$vault_cache" anchorhold search -- xena >/dev/null) ||
		[[ ! -d "$vault_cache/$vault_model" ]]; then
		warn "vault search model missing; rerun make install while online"
	fi

	return 0
}

expand_syscalls() {
	local item line

	for item in "$@"; do
		if [[ "$item" != @* ]]; then
			echo "$item"
			continue
		fi

		while read -r line; do
			if [[ -n "$line" && "$line" != "#"* && "$line" != "$item" ]]; then
				expand_syscalls "$line"
			fi
		done < <(systemd-analyze syscall-filter --no-pager "$item")
	done
}

allowed_syscalls() {
	local unit=$1 value
	local -A allowed=()

	while IFS= read -r value; do
		local -a items=()
		local name

		if [[ "$value" == "~"* ]]; then
			read -ra items <<<"${value#\~}"
			while read -r name; do
				unset "allowed[$name]"
			done < <(expand_syscalls "${items[@]}")
		else
			read -ra items <<<"$value"
			while read -r name; do
				allowed[$name]=1
			done < <(expand_syscalls "${items[@]}")
		fi
	done < <(sed -n 's/^SystemCallFilter=//p' "$unit")

	printf '%s\n' "${!allowed[@]}" | sort | tr '\n' ' ' | sed 's/ $//'
}

install_trace_files() {
	local file name dir syscalls

	for file in "$destdir"/etc/systemd/{system,user}/xena*.d/xena-trace.conf; do
		as_root rm -f "$file"
	done

	if [[ "$trace_mode" != complain ]]; then
		return
	fi

	for file in "$build_dir"/deploy/systemd/*; do
		if ! grep -q '^SystemCallFilter=' "$file"; then
			continue
		fi

		name=$(basename "$file")
		dir=user
		if is_system_unit "$name"; then
			dir=system
		fi

		syscalls=$(allowed_syscalls "$file")
		printf '[Service]\nSystemCallFilter=\nSystemCallLog=~%s\n' "$syscalls" >"$build_dir/$name.trace"
		install_file 0644 "$build_dir/$name.trace" "/etc/systemd/$dir/$name.d/xena-trace.conf"
	done
}

enable_units() {
	as_root systemctl daemon-reload
	systemctl --user daemon-reload
	as_root systemctl restart systemd-journald

	if [[ ${#installed_system_units[@]} -gt 0 ]]; then
		as_root systemctl enable "${installed_system_units[@]}"
		as_root systemctl restart "${installed_system_units[@]}"
	fi

	if [[ ${#installed_user_units[@]} -gt 0 ]]; then
		systemctl --user enable "${installed_user_units[@]}"
		systemctl --user restart "${installed_user_units[@]}"
	fi
}

remove_dropped_network() {
	local dir="$destdir/usr/local/share/xena/libvirt"

	if [[ -f "$build_dir/deploy/libvirt/xena-net.xml" || ! -d "$dir" ]]; then
		return
	fi

	as_root virsh -c qemu:///system net-destroy xena >/dev/null 2>&1 || true

	as_root virsh -c qemu:///system net-undefine xena ||
		warn "removing libvirt network xena failed"

	as_root rm -rf "$dir"
}

restart_changed_network() {
	local live inactive

	live=$(as_root virsh -c qemu:///system net-dumpxml xena)
	inactive=$(as_root virsh -c qemu:///system net-dumpxml --inactive xena)

	if [[ "$(printf '%s\n' "$live" | sed "s/ connections='[0-9]*'//")" == "$inactive" ]]; then
		return
	fi

	if [[ "$live" == *"connections="* ]]; then
		warn "skipping restart of libvirt network xena: a VM is attached, run xena vm stop then make install again"
		return
	fi

	echo "restarting libvirt network xena to apply its new definition"
	as_root virsh -c qemu:///system net-destroy xena
	as_root virsh -c qemu:///system net-start xena
}

define_network() {
	local xml="$destdir/usr/local/share/xena/libvirt/xena-net.xml"

	if [[ ! -f "$xml" ]]; then
		return
	fi

	as_root virsh -c qemu:///system net-define "$xml"
	as_root virsh -c qemu:///system net-autostart xena

	if ! as_root virsh -c qemu:///system net-list --name | grep -xF xena >/dev/null; then
		as_root virsh -c qemu:///system net-start xena
	else
		restart_changed_network
	fi
}

install_tag() {
	local tag

	check_not_root
	check_not_cut
	check_setfacl
	tag=$(resolve_tag "${1:-}")
	verify_tag "$tag"

	build_dir=$(mktemp -d)
	trap 'rm -rf "$build_dir"' EXIT

	echo "building xena $tag"
	build "refs/tags/$tag" "$tag"
	render_vm_config

	echo "installing xena $tag system files (sudo may ask for your password)"
	install_build

	echo "installed xena $tag"
	update_vm
}

update_vm() {
	xena vm update || warn "the vm was not updated, see above; run make vm-update"
}

write_trace_marker() {
	if [[ -n "$trace_mode" ]]; then
		printf '%s %s\n' "$trace_commit" "$trace_mode" >"$build_dir/trace-mode"
		install_file 0644 "$build_dir/trace-mode" "$trace_marker"
		check_vm_stopped
		as_root sysctl -q -w kernel.printk_ratelimit=0
	fi
}

install_build() {
	write_trace_marker
	install_files
	install_apparmor
	create_users
	create_dirs
	install_trace_files
	seed_vault_model
	check_not_cut

	if [[ -n "$trace_mode" ]]; then
		echo ">> touch your YubiKey when it blinks: the token service is unlocking"
	fi

	enable_units
	remove_dropped_network
	define_network

	if [[ -z "$trace_mode" && -e "$destdir$trace_marker" ]]; then
		as_root sysctl -q -w kernel.printk_ratelimit=5
		as_root rm -f "$destdir$trace_marker"
	fi
}

check_vm_stopped() {
	local names state

	echo "the trace lifts confinement, so it needs the Xena VM stopped (sudo may ask for your password)"

	if ! names=$(virsh -r -c qemu:///system list --all --name 2>/dev/null); then
		refuse "refusing trace: cannot read vm state from libvirt"
	fi

	if ! grep -qxF "$vm_name" <<<"$names"; then
		return 0
	fi

	if ! state=$(virsh -r -c qemu:///system domstate "$vm_name" 2>/dev/null); then
		refuse "refusing trace: cannot read vm state from libvirt"
	fi

	if [[ "$state" != "shut off" ]]; then
		refuse "refusing trace: vm $vm_name is $state, stop it first"
	fi
}

trace() {
	local mode=${1:-complain}

	if [[ "$mode" != complain && "$mode" != enforce ]]; then
		refuse "refusing trace mode $mode: want enforce or nothing"
	fi

	check_not_root
	check_not_cut
	check_setfacl
	check_vm_stopped

	if [[ -n "$(git -C "$repo_dir" status --porcelain)" ]]; then
		refuse "refusing trace: worktree has uncommitted changes"
	fi

	trace_commit=$(git -C "$repo_dir" rev-parse HEAD)
	trace_mode=$mode
	if [[ "$mode" == complain ]]; then
		apparmor_flags=(-C)
	fi

	build_dir=$(mktemp -d)
	trap 'rm -rf "$build_dir"' EXIT

	echo "tracing $trace_commit in $mode mode from $(date '+%Y-%m-%d %H:%M:%S %Z')"
	build "$trace_commit" "trace-$(git -C "$repo_dir" rev-parse --short HEAD)"
	render_vm_config
	install_build

	echo "installed trace build $trace_commit"
}

trace_end() {
	install_tag
}

case "${1:-}" in
install)
	shift
	install_tag "$@"
	;;
trace)
	shift
	trace "$@"
	;;
trace-end)
	trace_end
	;;
uninstall)
	exec "$script_dir/uninstall.sh"
	;;
*)
	echo "usage: install.sh install [VERSION] | trace [enforce] | trace-end | uninstall" >&2
	exit 2
	;;
esac
