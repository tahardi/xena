#!/usr/bin/env bash
set -euo pipefail

proxy="http://{{.BridgeAddress}}:{{.ProxyPort}}"
export HTTP_PROXY="$proxy" HTTPS_PROXY="$proxy" http_proxy="$proxy" https_proxy="$proxy"
export NPM_CONFIG_GLOBALCONFIG=/etc/npmrc
export HOME=/root
export DEBIAN_FRONTEND=noninteractive

apt-get install -y -o Dpkg::Options::=--force-confold \
	qemu-guest-agent \
	unattended-upgrades \
	docker.io \
	rootlesskit \
	uidmap \
	slirp4netns \
	dbus-user-session \
	socat \
	tmux \
	git \
	gh \
	jq \
	sqlite3 \
	coreutils \
	findutils \
	nodejs \
	npm \
	make \
	g++ \
	python3 \
	python3-yaml \
	tigervnc-standalone-server \
	openbox \
	fonts-dejavu-core \
	libnss3 \
	libatk-bridge2.0-0t64 \
	libgtk-3-0t64 \
	libgbm1 \
	libasound2t64 \
	libxss1 \
	libxshmfence1 \
	libdrm2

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
apt-get clean
truncate -s 0 /etc/machine-id
