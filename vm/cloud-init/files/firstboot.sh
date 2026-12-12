#!/usr/bin/env bash
set -euo pipefail

proxy="http://{{.BridgeAddress}}:{{.ProxyPort}}"
export HTTP_PROXY="$proxy" HTTPS_PROXY="$proxy" http_proxy="$proxy" https_proxy="$proxy"
export NPM_CONFIG_GLOBALCONFIG=/etc/npmrc
export HOME=/root

systemctl start qemu-guest-agent

systemctl disable --now docker.service docker.socket containerd.service
apt-get purge -y snapd
systemctl disable --now motd-news.timer

sysctl --system
install -d -m 0755 /etc/apparmor.d/disable
ln -sf /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/
apparmor_parser -r /etc/apparmor.d/bwrap
systemctl restart systemd-resolved

npm install --global "npm@{{.NpmVersion}}"
hash -r

if [[ "$(npm --version)" != "{{.NpmVersion}}" ]]; then
	echo "checking npm version: want {{.NpmVersion}}, got $(npm --version)" >&2
	exit 1
fi

npm install --global --ignore-scripts=false "@anthropic-ai/claude-code@{{.ClaudeCodeVersion}}"

git clone https://github.com/tahardi/dotclaude /usr/local/share/dotclaude
git -C /usr/local/share/dotclaude checkout --detach "{{.DotclaudeRef}}"
/usr/local/share/dotclaude/install.sh vm

install -d -o dev -g dev -m 0700 \
	/home/dev/.xena \
	/home/dev/.config \
	/home/dev/.config/xena \
	/home/dev/Documents \
	/home/dev/Documents/code \
	/home/dev/Documents/code/wts
chown -R dev:dev /home/dev/.config

/usr/local/lib/xena/package-age
systemctl daemon-reload
systemctl enable --now xena-package-age.timer

systemd-tmpfiles --create /etc/tmpfiles.d/xena-display.conf
systemctl --global enable xena-display.service xena-wm.service
loginctl enable-linger dev

uid=$(id -u dev)
runtime_dir="/run/user/$uid"

for _ in $(seq 1 60); do
	if [[ -S "$runtime_dir/bus" ]]; then
		break
	fi
	sleep 1
done

if [[ ! -S "$runtime_dir/bus" ]]; then
	echo "waiting for dev's user bus: $runtime_dir/bus did not appear in 60 seconds" >&2
	exit 1
fi

rootless_bin=/usr/local/lib/xena/docker-rootless
install -d -m 0755 "$rootless_bin"
ln -sf /usr/share/docker.io/contrib/dockerd-rootless.sh "$rootless_bin/dockerd-rootless.sh"
ln -sf /usr/bin/docker "$rootless_bin/docker"

runuser -u dev -- env \
	PATH="$rootless_bin:/usr/sbin:/usr/bin:/sbin:/bin" \
	XDG_RUNTIME_DIR="$runtime_dir" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$runtime_dir/bus" \
	/usr/share/docker.io/contrib/dockerd-rootless-setuptool.sh install

if systemctl cat ssh.socket >/dev/null 2>&1; then
	systemctl restart ssh.socket
fi
systemctl restart ssh
