#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_dir=${XENA_REPO_DIR:-$(dirname "$script_dir")}
vm_yaml="$repo_dir/config/vm.yaml"
dotclaude_url=${XENA_DOTCLAUDE_URL:-https://github.com/tahardi/dotclaude}
dist_tags_url=https://registry.npmjs.org/-/package/@anthropic-ai/claude-code/dist-tags

refuse() {
	echo "$*" >&2
	exit 1
}

set_key() {
	local key=$1 new=$2 old

	old=$(sed -n "s/^$key: \"\(.*\)\"$/\1/p" "$vm_yaml")
	if [[ -z "$old" ]]; then
		refuse "updating $key in $vm_yaml: no line matches"
	fi

	if [[ "$old" == "$new" ]]; then
		echo "$key already $new"
		return
	fi

	sed -i "s/^$key: \".*\"$/$key: \"$new\"/" "$vm_yaml"
	echo "$key: $old -> $new"
}

bump_claude() {
	local tags version

	tags=$(curl -fsS --max-time 30 "$dist_tags_url") ||
		refuse "fetching the latest Claude Code version from registry.npmjs.org failed"
	version=$(jq -r .latest <<<"$tags") ||
		refuse "reading the latest Claude Code version: got \"$tags\", want X.Y.Z"

	if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
		refuse "reading the latest Claude Code version: got \"$version\", want X.Y.Z"
	fi

	set_key claude_code_version "$version"
}

bump_dotclaude() {
	local out ref

	out=$(timeout 30 git ls-remote "$dotclaude_url" refs/heads/main 2>/dev/null) ||
		refuse "reading dotclaude main from $dotclaude_url failed"
	ref=${out%%[[:space:]]*}

	if [[ ! "$ref" =~ ^[0-9a-f]{40}$ ]]; then
		refuse "reading dotclaude main from $dotclaude_url: got \"$ref\", want a 40-character commit"
	fi

	set_key dotclaude_ref "$ref"
}

case "${1:-}" in
claude) bump_claude ;;
dotclaude) bump_dotclaude ;;
*)
	echo "usage: bump.sh claude | dotclaude" >&2
	exit 2
	;;
esac
