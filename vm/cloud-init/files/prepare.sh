#!/usr/bin/env bash
set -euo pipefail

proxy="http://{{.BridgeAddress}}:{{.ProxyPort}}"
export HTTP_PROXY="$proxy" HTTPS_PROXY="$proxy" http_proxy="$proxy" https_proxy="$proxy"
export NPM_CONFIG_GLOBALCONFIG=/etc/npmrc
export HOME=/root

systemctl disable --now docker.service docker.socket containerd.service
apt-get purge -y snapd
systemctl disable --now motd-news.timer

npm install --global "npm@{{.NpmVersion}}"
hash -r

if [[ "$(npm --version)" != "{{.NpmVersion}}" ]]; then
	echo "checking npm version: want {{.NpmVersion}}, got $(npm --version)" >&2
	exit 1
fi

npm install --global --ignore-scripts=false "@anthropic-ai/claude-code@{{.ClaudeCodeVersion}}"

rootless_bin=/usr/local/lib/xena/docker-rootless
install -d -m 0755 "$rootless_bin"
ln -sf /usr/share/docker.io/contrib/dockerd-rootless.sh "$rootless_bin/dockerd-rootless.sh"
ln -sf /usr/bin/docker "$rootless_bin/docker"

rm -rf /root/.npm
