package vm_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/tahardi/xena"
	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/vm"
)

const (
	skKeyType   = "sk-ssh-ed25519@openssh.com"
	plainType   = "ssh-ed25519"
	proxyURL    = "http://192.168.150.1:3128"
	testRef     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	agentPath   = "/usr/local/lib/xena/xena-agent"
	guardDir    = "/usr/local/lib/xena/guard/"
	firstboot   = "/usr/local/lib/xena/firstboot.sh"
	fakeGitHub  = "ghs_FAKEsecret000000000000000000000000"
	fakeJira    = "ATATTFAKEsecret0000"
	fakeClaude  = "sk-ant-FAKEsecret0000"
	fakeDiskKey = "FAKE-DISK-KEY-0000"
)

type seedFile struct {
	Path        string `yaml:"path"`
	Owner       string `yaml:"owner"`
	Permissions string `yaml:"permissions"`
	Encoding    string `yaml:"encoding"`
	Content     string `yaml:"content"`
	Append      bool   `yaml:"append"`
	Defer       bool   `yaml:"defer"`
	decoded     string
}

func sshBlob(t *testing.T, keyType string) string {
	t.Helper()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	blob := appendSSHString(nil, []byte(keyType))
	blob = appendSSHString(blob, pub)
	if keyType == skKeyType {
		blob = appendSSHString(blob, []byte("ssh:"))
	}

	return base64.StdEncoding.EncodeToString(blob)
}

func appendSSHString(buf, value []byte) []byte {
	// Test key fields are a few dozen bytes, far below the uint32 limit.
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(value))) //nolint:gosec
	return append(buf, value...)
}

func validSeedData(t *testing.T) vm.SeedData {
	t.Helper()

	return vm.SeedData{
		Hostname:          "xena-dev",
		InstanceID:        "xena-dev-1792800000",
		MAC:               "52:54:00:78:65:6e",
		VMAddress:         "192.168.150.10",
		Prefix:            24,
		BridgeAddress:     "192.168.150.1",
		ProxyPort:         3128,
		InteractiveKey:    skKeyType + " " + sshBlob(t, skKeyType) + " taylor@desktop",
		BackupKey:         skKeyType + " " + sshBlob(t, skKeyType) + " taylor@backup",
		CarryKey:          skKeyType + " " + sshBlob(t, skKeyType) + " xena-5c-nfc-2",
		AutomationKey:     plainType + " " + sshBlob(t, plainType) + " xena-automation",
		ClaudeCodeVersion: "2.1.0",
		NpmVersion:        "11.21.2",
		DotclaudeRef:      testRef,
		GitName:           "xena-dev[bot]",
		GitEmail:          "1+xena-dev[bot]@users.noreply.github.com",
		BuiltAt:           time.Date(2026, time.November, 2, 0, 0, 0, 0, time.UTC),
	}
}

func parseUserData(t *testing.T, seed vm.Seed) (map[string]any, map[string]seedFile) {
	t.Helper()

	first, _, found := strings.Cut(string(seed.UserData), "\n")
	require.True(t, found)
	require.Equal(t, "#cloud-config", first)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(seed.UserData, &doc))

	var parsed struct {
		WriteFiles []seedFile `yaml:"write_files"`
	}
	require.NoError(t, yaml.Unmarshal(seed.UserData, &parsed))

	files := make(map[string]seedFile, len(parsed.WriteFiles))
	for _, file := range parsed.WriteFiles {
		require.Equal(t, "b64", file.Encoding, file.Path)

		decoded, err := base64.StdEncoding.DecodeString(file.Content)
		require.NoError(t, err, file.Path)

		file.decoded = string(decoded)
		files[file.Path] = file
	}

	return doc, files
}

func anyStrings(t *testing.T, values []any) []string {
	t.Helper()

	out := make([]string, 0, len(values))
	for _, value := range values {
		text, ok := value.(string)
		require.True(t, ok)

		out = append(out, text)
	}

	return out
}

func keyMirror() []any {
	return []any{map[string]any{"arches": []any{"default"}, "uri": "mirror+file:/etc/apt/xena-mirrors.txt"}}
}

func TestNewSeedData(t *testing.T) {
	// given
	c := config.VM{
		Name: "xena-dev",
		Network: config.VMNetwork{
			BridgeAddress: "192.168.150.1",
			VMAddress:     "192.168.150.10",
			Prefix:        24,
			MAC:           "52:54:00:78:65:6e",
		},
		ProxyPort:         3128,
		ClaudeCodeVersion: "2.1.0",
		NpmVersion:        "11.21.2",
		DotclaudeRef:      testRef,
		Git:               config.VMGit{Name: "bot", Email: "bot@example.com"},
	}
	now := time.Date(2026, time.November, 2, 0, 0, 0, 0, time.UTC)

	// when
	got := vm.NewSeedData(c, "interactive", "backup", "carry", "automation", now)

	// then
	require.Equal(t, vm.SeedData{
		Hostname:          "xena-dev",
		InstanceID:        "xena-dev-" + strconv.FormatInt(now.Unix(), 10),
		MAC:               "52:54:00:78:65:6e",
		VMAddress:         "192.168.150.10",
		BridgeAddress:     "192.168.150.1",
		Prefix:            24,
		ProxyPort:         3128,
		InteractiveKey:    "interactive",
		BackupKey:         "backup",
		CarryKey:          "carry",
		AutomationKey:     "automation",
		ClaudeCodeVersion: "2.1.0",
		NpmVersion:        "11.21.2",
		DotclaudeRef:      testRef,
		GitName:           "bot",
		GitEmail:          "bot@example.com",
		BuiltAt:           now,
	}, got)
}

func TestRenderSeed(t *testing.T) {
	// given
	seedData := validSeedData(t)
	seed, err := vm.RenderSeed(seedData)
	require.NoError(t, err)

	doc, files := parseUserData(t, seed)

	t.Run("happy path - user", func(t *testing.T) {
		// given
		users, ok := doc["users"].([]any)
		require.True(t, ok)

		// when
		user, ok := users[0].(map[string]any)

		// then
		require.True(t, ok)
		require.Len(t, users, 1)
		require.Equal(t, "dev", user["name"])
		require.NotContains(t, user, "sudo")
		require.NotContains(t, user, "groups")
		require.Equal(t, true, user["lock_passwd"])
		require.Equal(t, "/bin/bash", user["shell"])
		require.Equal(t, true, doc["disable_root"])
		require.Equal(t, false, doc["ssh_pwauth"])
		require.Equal(t, []any{"ed25519"}, doc["ssh_genkeytypes"])
	})

	t.Run("happy path - owners", func(t *testing.T) {
		// given
		devPrefix := "/home/dev/"

		// when
		got := files

		// then
		for filePath, file := range got {
			if strings.HasPrefix(filePath, devPrefix) {
				require.Equal(t, "dev:dev", file.Owner, filePath)
				require.True(t, file.Defer, filePath)
				continue
			}

			require.Equal(t, "root:root", file.Owner, filePath)
			require.False(t, file.Defer, filePath)
		}
	})

	t.Run("happy path - docker proxy", func(t *testing.T) {
		// given
		dropIn := "/home/dev/.config/systemd/user/docker.service.d/proxy.conf"

		// when
		file, found := files[dropIn]

		// then
		require.True(t, found)
		require.Contains(t, file.decoded, "Environment=HTTP_PROXY="+proxyURL)
		require.Contains(t, file.decoded, "Environment=HTTPS_PROXY="+proxyURL)
	})

	t.Run("happy path - empty git identity", func(t *testing.T) {
		// given
		data := validSeedData(t)
		data.GitName = ""
		data.GitEmail = ""

		// when
		_, renderErr := vm.RenderSeed(data)

		// then
		require.NoError(t, renderErr)
	})

	t.Run("happy path - sshd", func(t *testing.T) {
		// given
		want := []string{
			"PasswordAuthentication no",
			"KbdInteractiveAuthentication no",
			"PermitRootLogin no",
			"AuthenticationMethods publickey",
			"AllowUsers dev",
			"AuthorizedKeysFile /etc/ssh/authorized_keys/%u",
			"AllowAgentForwarding no",
			"AllowTcpForwarding yes",
			"PermitListen none",
			"PubkeyAuthOptions touch-required",
			"X11Forwarding no",
			"PermitTunnel no",
			"PermitUserEnvironment no",
			"AllowStreamLocalForwarding all",
			"StreamLocalBindUnlink yes",
			"HostKey /etc/ssh/ssh_host_ed25519_key",
			"ListenAddress 192.168.150.10",
		}

		// when
		lines := strings.Split(files["/etc/ssh/sshd_config.d/10-xena.conf"].decoded, "\n")

		// then
		for _, line := range want {
			require.Contains(t, lines, line)
		}

		for _, line := range lines {
			require.False(t, strings.HasPrefix(line, "PermitOpen"), line)
		}
	})

	t.Run("happy path - display", func(t *testing.T) {
		// given
		wantDisplay := []string{
			"ExecStart=/usr/bin/Xvnc :1 -geometry 1920x1080 -depth 24 -rfbport -1 " +
				"-rfbunixpath /run/xena-display/vnc.sock -rfbunixmode 0600 -SecurityTypes None " +
				"-AcceptCutText=0 -SendCutText=0 -SetPrimary=0 -SendPrimary=0 -nolisten tcp",
			"Restart=on-failure",
		}
		wantWM := []string{
			"After=xena-display.service",
			"Requires=xena-display.service",
			"Environment=DISPLAY=:1",
			"ExecStart=/usr/bin/openbox",
		}

		// when
		unit := files["/etc/systemd/user/xena-display.service"]
		wm := files["/etc/systemd/user/xena-wm.service"]
		tmpfiles := files["/etc/tmpfiles.d/xena-display.conf"]
		marker, found := files["/etc/xena/vm"]

		// then
		for _, f := range []seedFile{unit, wm, tmpfiles, marker} {
			require.Equal(t, "root:root", f.Owner)
			require.Equal(t, "0644", f.Permissions)
		}

		for _, line := range wantDisplay {
			require.Contains(t, strings.Split(unit.decoded, "\n"), line)
		}

		for _, line := range wantWM {
			require.Contains(t, strings.Split(wm.decoded, "\n"), line)
		}

		require.Equal(t, "d /run/xena-display 0700 dev dev -\n", tmpfiles.decoded)
		require.True(t, found)
		require.Empty(t, marker.decoded)
		require.Contains(t, strings.Split(files["/etc/environment"].decoded, "\n"), "DISPLAY=:1")

		script := files[firstboot].decoded
		enable := strings.Index(script, "systemctl --global enable xena-display.service xena-wm.service")
		linger := strings.Index(script, "loginctl enable-linger dev")
		require.GreaterOrEqual(t, enable, 0)
		require.Less(t, enable, linger)
		require.Contains(t, script, "systemd-tmpfiles --create /etc/tmpfiles.d/xena-display.conf")
	})

	t.Run("happy path - wait online", func(t *testing.T) {
		// given
		want := "[Service]\n" +
			"ExecStart=\n" +
			"ExecStart=/usr/lib/systemd/systemd-networkd-wait-online --any --ipv4 --timeout=30\n"

		// when
		file := files["/etc/systemd/system/systemd-networkd-wait-online.service.d/xena.conf"]

		// then
		require.Equal(t, "root:root", file.Owner)
		require.Equal(t, "0644", file.Permissions)
		require.Equal(t, want, file.decoded)
	})

	t.Run("happy path - keys", func(t *testing.T) {
		// given
		file := files["/etc/ssh/authorized_keys/dev"]

		// when
		lines := strings.Split(strings.TrimRight(file.decoded, "\n"), "\n")

		// then
		require.Equal(t, "root:root", file.Owner)
		require.Equal(t, "0644", file.Permissions)
		require.Equal(t, []string{
			seedData.InteractiveKey,
			seedData.BackupKey,
			seedData.CarryKey,
			`restrict,command="` + agentPath + `" ` + seedData.AutomationKey,
		}, lines)
	})

	t.Run("happy path - agent", func(t *testing.T) {
		// given
		want, readErr := xena.VMFiles.ReadFile("vm/agent/xena-agent")
		require.NoError(t, readErr)

		// when
		file := files[agentPath]

		// then
		require.Equal(t, "root:root", file.Owner)
		require.Equal(t, "0755", file.Permissions)
		require.Equal(t, string(want), file.decoded)
	})

	t.Run("happy path - guard scripts", func(t *testing.T) {
		// given
		scripts, globErr := fs.Glob(xena.VMFiles, "vm/guard/*.sh")
		require.NoError(t, globErr)

		// when
		_, keepFound := files[guardDir+".keep"]

		// then
		require.False(t, keepFound)
		require.NotEmpty(t, scripts)

		for _, script := range scripts {
			file, found := files[guardDir+path.Base(script)]
			require.True(t, found, script)
			require.Equal(t, "root:root", file.Owner)
			require.Equal(t, "0755", file.Permissions)
		}
	})

	t.Run("happy path - guard network values", func(t *testing.T) {
		// given
		data := validSeedData(t)
		data.BridgeAddress = "192.168.77.1"
		data.ProxyPort = 8888

		scripts, globErr := fs.Glob(xena.VMFiles, "vm/guard/*.sh")
		require.NoError(t, globErr)
		require.NotEmpty(t, scripts)

		proxyScripts := []string{
			"net-ip-literal.sh",
			"net-ipv6.sh",
			"net-lan.sh",
			"net-metadata.sh",
			"net-odd-port.sh",
			"net-rebind.sh",
			"net-unlisted.sh",
		}
		bridgeScripts := []string{"net-desktop-ports.sh", "net-dns-tunnel.sh"}

		// when
		changed, renderErr := vm.RenderSeed(data)
		require.NoError(t, renderErr)

		_, changedFiles := parseUserData(t, changed)

		// then
		for _, script := range scripts {
			file, found := changedFiles[guardDir+path.Base(script)]
			require.True(t, found, script)
			require.Equal(t, "root:root", file.Owner, script)
			require.Equal(t, "0755", file.Permissions, script)

			for _, unwanted := range []string{"{{", "<no value>", "192.168.150", "3128"} {
				require.NotContains(t, file.decoded, unwanted, script)
			}
		}

		for _, name := range proxyScripts {
			require.Contains(t, changedFiles[guardDir+name].decoded, `proxy="http://192.168.77.1:8888"`, name)
		}

		for _, name := range bridgeScripts {
			require.Contains(t, changedFiles[guardDir+name].decoded, `bridge="192.168.77.1"`, name)
		}
	})

	t.Run("happy path - proxy", func(t *testing.T) {
		// given
		file := files["/etc/environment"]

		// when
		apt, ok := doc["apt"].(map[string]any)

		// then
		require.True(t, ok)
		require.False(t, file.Append)
		require.True(t, strings.HasPrefix(file.decoded, "PATH=\""), file.decoded)
		for _, want := range []string{
			"HTTP_PROXY=" + proxyURL,
			"HTTPS_PROXY=" + proxyURL,
			"http_proxy=" + proxyURL,
			"https_proxy=" + proxyURL,
			"NO_PROXY=localhost,127.0.0.1",
			"NPM_CONFIG_GLOBALCONFIG=/etc/npmrc",
		} {
			require.Contains(t, file.decoded, want)
		}
		require.Equal(t, proxyURL, apt["http_proxy"])
		require.Equal(t, proxyURL, apt["https_proxy"])
		require.Equal(t, keyMirror(), apt["primary"])
	})

	t.Run("happy path - packages come from the prepared image", func(t *testing.T) {
		// given
		apt, ok := doc["apt"].(map[string]any)
		require.True(t, ok)

		// when
		upgrades := files["/etc/apt/apt.conf.d/20auto-upgrades"].decoded
		mirrors := files["/etc/apt/xena-mirrors.txt"].decoded

		// then
		require.NotContains(t, doc, "packages")
		require.Equal(t, false, doc["package_update"])
		require.Equal(t, proxyURL, apt["http_proxy"])
		require.Equal(t, proxyURL, apt["https_proxy"])
		require.Equal(t, keyMirror(), apt["primary"])
		require.Equal(
			t,
			"http://archive.ubuntu.com/ubuntu\nhttp://us.archive.ubuntu.com/ubuntu\nhttp://mirrors.edge.kernel.org/ubuntu\n",
			mirrors,
		)
		require.Contains(t, upgrades, `APT::Periodic::Unattended-Upgrade "1";`)
		require.Contains(t, upgrades, `Unattended-Upgrade::Automatic-Reboot "false";`)
	})

	t.Run("happy path - package rules", func(t *testing.T) {
		// given
		pnpm := files["/home/dev/.config/pnpm/rc"]
		packageAge := files["/usr/local/lib/xena/package-age"]

		// when
		npmrc := files["/etc/npmrc"].decoded
		timer := files["/etc/systemd/system/xena-package-age.timer"].decoded

		// then
		require.Contains(t, npmrc, "ignore-scripts=true")
		require.Contains(t, npmrc, "min-release-age=7")
		require.Equal(t, "dev:dev", pnpm.Owner)
		require.True(t, pnpm.Defer)
		require.Contains(t, pnpm.decoded, "minimum-release-age=10080")
		require.Contains(t, files["/etc/pip.conf"].decoded, "only-binary = :all:")
		require.Equal(t, "root:root", packageAge.Owner)
		require.Equal(t, "0755", packageAge.Permissions)
		require.Contains(t, packageAge.decoded, "exclude-newer")
		require.Contains(t, packageAge.decoded, "7 days ago")
		require.Contains(t, packageAge.decoded, "no-build = true")
		require.Contains(t, timer, "OnCalendar=daily")
		require.Contains(t, timer, "Persistent=true")
		require.Contains(
			t,
			files["/etc/systemd/system/xena-package-age.service"].decoded,
			"ExecStart=/usr/local/lib/xena/package-age",
		)
	})

	t.Run("happy path - first boot", func(t *testing.T) {
		// given
		want := []string{
			`checkout --detach "` + testRef + `"`,
			"install.sh vm",
			"loginctl enable-linger dev",
			`PATH="$rootless_bin:/usr/sbin:/usr/bin:/sbin:/bin"`,
			"/usr/share/docker.io/contrib/dockerd-rootless-setuptool.sh install",
		}
		moved := []string{
			"npm install",
			"apt-get purge -y snapd",
			"systemctl disable --now docker.service",
		}

		// when
		script := files[firstboot]

		// then
		require.Equal(t, "0755", script.Permissions)
		for _, line := range want {
			require.Contains(t, script.decoded, line)
		}
		for _, line := range moved {
			require.NotContains(t, script.decoded, line)
		}
		require.Equal(t, []any{[]any{firstboot}}, doc["runcmd"])
		require.Contains(t, script.decoded, "systemctl start qemu-guest-agent || {\n\tpoweroff\n\texit 1\n}\n")

		home := strings.Index(script.decoded, "export HOME=/root")
		checkout := strings.Index(script.decoded, "checkout --detach")
		install := strings.Index(script.decoded, "install.sh vm")
		require.GreaterOrEqual(t, home, 0)
		require.Less(t, home, install)
		require.Less(t, checkout, install)

		modules := strings.Index(script.decoded, "echo nf_tables >/etc/modules-load.d/xena-rootless-docker.conf\nmodprobe nf_tables\n")
		setup := strings.Index(script.decoded, "dockerd-rootless-setuptool.sh install")
		require.GreaterOrEqual(t, modules, 0)
		require.Less(t, modules, setup)
	})

	t.Run("happy path - git and gh", func(t *testing.T) {
		// given
		helperFile := "/home/dev/.config/xena/github-token"

		// when
		gitconfig := files["/etc/gitconfig"].decoded
		wrapper := files["/usr/local/bin/gh"].decoded

		// then
		require.Contains(t, gitconfig, "name = xena-dev[bot]")
		require.Contains(t, gitconfig, helperFile)
		require.Contains(t, wrapper, "exec /usr/bin/gh")
		require.Contains(t, wrapper, helperFile)
	})

	t.Run("happy path - rebuild reminder", func(t *testing.T) {
		// given
		file := files["/etc/update-motd.d/99-xena-rebuild"]

		// when
		text := file.decoded

		// then
		require.Equal(t, "0755", file.Permissions)
		require.Contains(t, text, "2026-11-02")
		require.Contains(t, text, "2026-12-02")
	})

	t.Run("happy path - network", func(t *testing.T) {
		// given
		var parsed struct {
			Network struct {
				Version   int `yaml:"version"`
				Ethernets map[string]map[string]any
			} `yaml:"network"`
		}

		// when
		unmarshalErr := yaml.Unmarshal(seed.NetworkConfig, &parsed)

		// then
		require.NoError(t, unmarshalErr)
		require.Equal(t, 2, parsed.Network.Version)
		require.Len(t, parsed.Network.Ethernets, 1)
		for _, ethernet := range parsed.Network.Ethernets {
			require.Equal(t, map[string]any{"macaddress": "52:54:00:78:65:6e"}, ethernet["match"])
			require.Equal(t, []any{"192.168.150.10/24"}, ethernet["addresses"])
			require.Equal(t, false, ethernet["dhcp4"])
			require.Equal(t, false, ethernet["dhcp6"])
			require.Equal(t, false, ethernet["accept-ra"])
			require.Equal(t, []any{}, ethernet["link-local"])
			require.Equal(t, []any{map[string]any{"to": "default", "via": "192.168.150.1"}}, ethernet["routes"])
			require.NotContains(t, ethernet, "nameservers")
		}
		require.Contains(t, files["/etc/sysctl.d/60-xena.conf"].decoded, "net.ipv6.conf.all.disable_ipv6 = 1")
		require.Contains(t, files["/etc/systemd/resolved.conf.d/xena.conf"].decoded, "LLMNR=no")
		require.Contains(t, files["/etc/systemd/resolved.conf.d/xena.conf"].decoded, "MulticastDNS=no")
	})

	t.Run("happy path - claude sandbox", func(t *testing.T) {
		// given
		profile := files["/etc/apparmor.d/bwrap"]

		// when
		script := files[firstboot].decoded

		// then
		require.Equal(t, "0644", profile.Permissions)
		require.Contains(t, profile.decoded, "profile bwrap /usr/bin/bwrap flags=(unconfined) {")
		require.Contains(t, profile.decoded, "  userns,")
		require.Contains(t, script, "ln -sf /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/")
		require.Less(
			t,
			strings.Index(script, "ln -sf /etc/apparmor.d/bwrap-userns-restrict"),
			strings.Index(script, "apparmor_parser -r /etc/apparmor.d/bwrap"),
		)
		require.Contains(t, script, "apparmor_parser -r /etc/apparmor.d/bwrap")
	})

	t.Run("happy path - maple sandbox", func(t *testing.T) {
		// given
		profile := files["/etc/apparmor.d/maple"]

		// when
		script := files[firstboot].decoded

		// then
		require.Equal(t, "0644", profile.Permissions)
		require.Contains(
			t,
			profile.decoded,
			"profile maple-dev /home/dev/Documents/code/**/node_modules/electron/dist/electron flags=(unconfined) {",
		)
		require.Contains(t, profile.decoded, "profile maple-app /home/dev/.local/share/maple/app/maple flags=(unconfined) {")
		require.Contains(t, profile.decoded, "  userns,")
		require.NotContains(t, profile.decoded, "@HOME@")
		require.Contains(t, script, "apparmor_parser -r /etc/apparmor.d/maple")
		require.Less(
			t,
			strings.Index(script, "apparmor_parser -r /etc/apparmor.d/bwrap"),
			strings.Index(script, "apparmor_parser -r /etc/apparmor.d/maple"),
		)
	})

	t.Run("happy path - meta-data", func(t *testing.T) {
		// given
		want := "instance-id: xena-dev-1792800000\nlocal-hostname: xena-dev\n"

		// when
		got := string(seed.MetaData)

		// then
		require.Equal(t, want, got)
	})

	t.Run("happy path - no secrets", func(t *testing.T) {
		// given
		secretsDir := t.TempDir()
		t.Setenv("GITHUB_TOKEN", fakeGitHub)
		t.Setenv("JIRA_API_TOKEN", fakeJira)
		t.Setenv("ANTHROPIC_API_KEY", fakeClaude)
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "vm-disk-key.age"), []byte(fakeDiskKey), 0o600))

		// when
		rendered, renderErr := vm.RenderSeed(seedData)

		// then
		require.NoError(t, renderErr)

		_, renderedFiles := parseUserData(t, rendered)
		agent := renderedFiles[agentPath]
		userData := strings.ReplaceAll(string(rendered.UserData), agent.Content, "")
		outputs := []string{userData, string(rendered.MetaData), string(rendered.NetworkConfig)}
		for filePath, file := range renderedFiles {
			if filePath != agentPath {
				outputs = append(outputs, file.decoded)
			}
		}
		for _, secret := range []string{fakeGitHub, fakeJira, fakeClaude, fakeDiskKey} {
			require.NotContains(t, agent.decoded, secret)
		}

		patterns := []*regexp.Regexp{
			regexp.MustCompile(`ghs_`),
			regexp.MustCompile(`ghp_`),
			regexp.MustCompile(`github_pat_`),
			regexp.MustCompile(`ATATT`),
			regexp.MustCompile(`sk-ant-`),
			regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
			regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
		}
		for _, output := range outputs {
			for _, secret := range []string{fakeGitHub, fakeJira, fakeClaude, fakeDiskKey} {
				require.NotContains(t, output, secret)
			}
			for _, pattern := range patterns {
				require.False(t, pattern.MatchString(output), pattern.String())
			}
		}
	})

	sk := skKeyType + " " + sshBlob(t, skKeyType) + " x"
	plain := plainType + " " + sshBlob(t, plainType) + " x"
	errorTests := []struct {
		name   string
		mutate func(*vm.SeedData)
	}{
		{name: "error - interactive key not sk", mutate: func(d *vm.SeedData) { d.InteractiveKey = plain }},
		{name: "error - backup key not sk", mutate: func(d *vm.SeedData) { d.BackupKey = plain }},
		{name: "error - carry key not sk", mutate: func(d *vm.SeedData) { d.CarryKey = plain }},
		{name: "error - automation key is sk", mutate: func(d *vm.SeedData) { d.AutomationKey = sk }},
		{name: "error - interactive key has newline", mutate: func(d *vm.SeedData) { d.InteractiveKey = sk + "\n" + sk }},
		{name: "error - backup key has newline", mutate: func(d *vm.SeedData) { d.BackupKey = sk + "\n" + sk }},
		{name: "error - carry key has newline", mutate: func(d *vm.SeedData) { d.CarryKey = sk + "\n" + sk }},
		{name: "error - automation key has newline", mutate: func(d *vm.SeedData) { d.AutomationKey = plain + "\n" }},
		{name: "error - key has leading option", mutate: func(d *vm.SeedData) { d.AutomationKey = `command="x" ` + plain }},
		{name: "error - claude version latest", mutate: func(d *vm.SeedData) { d.ClaudeCodeVersion = "latest" }},
		{name: "error - npm version latest", mutate: func(d *vm.SeedData) { d.NpmVersion = "latest" }},
		{name: "error - npm version empty", mutate: func(d *vm.SeedData) { d.NpmVersion = "" }},
		{name: "error - dotclaude ref main", mutate: func(d *vm.SeedData) { d.DotclaudeRef = "main" }},
		{name: "error - vm address example", mutate: func(d *vm.SeedData) { d.VMAddress = "example" }},
		{name: "error - vm address ipv6", mutate: func(d *vm.SeedData) { d.VMAddress = "fd00::1" }},
		{name: "error - bridge address example", mutate: func(d *vm.SeedData) { d.BridgeAddress = "example" }},
		{name: "error - mac wrong prefix", mutate: func(d *vm.SeedData) { d.MAC = "aa:bb:cc:dd:ee:ff" }},
		{name: "error - empty carry key", mutate: func(d *vm.SeedData) { d.CarryKey = "" }},
		{name: "error - sk key has leading option", mutate: func(d *vm.SeedData) { d.BackupKey = `command="x" ` + sk }},
		{name: "error - short dotclaude ref", mutate: func(d *vm.SeedData) { d.DotclaudeRef = strings.Repeat("a", 39) }},
		{name: "error - hostname has newline", mutate: func(d *vm.SeedData) { d.Hostname = "xena\nx: y" }},
		{name: "error - instance id has newline", mutate: func(d *vm.SeedData) { d.InstanceID = "xena\nx: y" }},
		{name: "error - git name has newline", mutate: func(d *vm.SeedData) { d.GitName = "bot\n[credential]" }},
		{name: "error - git email has newline", mutate: func(d *vm.SeedData) { d.GitEmail = "a@b\n[credential]" }},
		{name: "error - prefix zero", mutate: func(d *vm.SeedData) { d.Prefix = 0 }},
		{name: "error - prefix above 32", mutate: func(d *vm.SeedData) { d.Prefix = 33 }},
		{name: "error - proxy port zero", mutate: func(d *vm.SeedData) { d.ProxyPort = 0 }},
		{name: "error - proxy port above 65535", mutate: func(d *vm.SeedData) { d.ProxyPort = 65536 }},
	}
	for _, tt := range errorTests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			data := validSeedData(t)
			tt.mutate(&data)

			// when
			_, renderErr := vm.RenderSeed(data)

			// then
			require.ErrorIs(t, renderErr, vm.ErrInvalidSeedData)
			require.ErrorContains(t, renderErr, "validating seed data: ")
		})
	}
}

func TestRenderPrepareSeed(t *testing.T) {
	prepareData := func() vm.SeedData {
		return vm.SeedData{
			Hostname:          "xena-dev",
			InstanceID:        "prepare-1792800000",
			MAC:               "52:54:00:78:65:6e",
			VMAddress:         "192.168.150.10",
			Prefix:            24,
			BridgeAddress:     "192.168.150.1",
			ProxyPort:         3128,
			ClaudeCodeVersion: "2.1.0",
			NpmVersion:        "11.21.2",
		}
	}

	t.Run("happy path - packages and mirror", func(t *testing.T) {
		// given
		data := prepareData()
		data.Mirrors = []string{"http://b.test/ubuntu", "http://a.test/ubuntu"}
		want := []any{
			"qemu-guest-agent", "unattended-upgrades", "docker.io", "rootlesskit", "uidmap", "slirp4netns",
			"dbus-user-session", "socat", "tmux", "git", "gh", "jq", "sqlite3", "coreutils", "findutils", "nodejs",
			"npm", "make", "g++", "python3", "python3-yaml", "tigervnc-standalone-server", "openbox", "fonts-dejavu-core",
			"libnss3", "libatk-bridge2.0-0t64", "libgtk-3-0t64", "libgbm1", "libasound2t64", "libxss1", "libxshmfence1", "libdrm2",
		}

		// when
		seed, err := vm.RenderPrepareSeed(data)

		// then
		require.NoError(t, err)
		doc, _ := parseUserData(t, seed)
		apt, ok := doc["apt"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, true, doc["package_update"])
		require.Equal(t, []any{}, doc["users"])
		require.Equal(t, true, doc["disable_root"])
		require.Equal(t, false, doc["ssh_pwauth"])
		require.Equal(t, []any{"qemu-guest-agent"}, doc["packages"])
		require.Equal(t, keyMirror(), apt["primary"])
		require.Equal(t, proxyURL, apt["http_proxy"])
		require.Equal(t, proxyURL, apt["https_proxy"])
		require.Equal(
			t,
			[]any{
				"systemctl start qemu-guest-agent || poweroff",
				"/usr/local/lib/xena/prepare.sh",
			},
			doc["runcmd"],
		)
		_, files := parseUserData(t, seed)
		script := files["/usr/local/lib/xena/prepare.sh"].decoded
		require.Equal(t, "http://b.test/ubuntu\nhttp://a.test/ubuntu\n", files["/etc/apt/xena-mirrors.txt"].decoded)
		require.Contains(t, script, "apt-get install -y -o Dpkg::Options::=--force-confold \\\n\t"+strings.Join(anyStrings(t, want), " \\\n\t")+"\n")
		require.Less(t, strings.Index(script, "apt-get install -y"), strings.Index(script, "npm install"))
		require.Contains(t, string(seed.MetaData), "instance-id: prepare-1792800000\n")
		require.Contains(t, string(seed.NetworkConfig), "192.168.150.10/24")
	})

	t.Run("happy path - preinstalls shared tools", func(t *testing.T) {
		// given
		data := prepareData()
		ordered := []string{
			"export NPM_CONFIG_GLOBALCONFIG=/etc/npmrc",
			`npm install --global "npm@11.21.2"`,
			"hash -r",
			`if [[ "$(npm --version)" != "11.21.2" ]]; then`,
			`npm install --global --ignore-scripts=false "@anthropic-ai/claude-code@2.1.0"`,
		}
		contains := []string{
			`HTTPS_PROXY="$proxy"`,
			"apt-get purge -y snapd",
			"systemctl disable --now docker.service docker.socket containerd.service",
			"systemctl disable --now motd-news.timer",
			"rm -rf /root/.npm",
			`ln -sf /usr/share/docker.io/contrib/dockerd-rootless.sh "$rootless_bin/dockerd-rootless.sh"`,
			`ln -sf /usr/bin/docker "$rootless_bin/docker"`,
		}
		cleanup := "rm -rf /root/.npm\napt-get clean\ntruncate -s 0 /etc/machine-id\n"

		// when
		seed, err := vm.RenderPrepareSeed(data)

		// then
		require.NoError(t, err)
		_, files := parseUserData(t, seed)

		script := files["/usr/local/lib/xena/prepare.sh"]
		require.Equal(t, "root:root", script.Owner)
		require.Equal(t, "0755", script.Permissions)

		last := -1
		for _, line := range ordered {
			index := strings.Index(script.decoded, line)
			require.Greater(t, index, last, line)
			last = index
		}

		for _, line := range contains {
			require.Contains(t, script.decoded, line)
		}

		require.True(t, strings.HasSuffix(script.decoded, cleanup))

		npmrc := files["/etc/npmrc"]
		require.Contains(t, npmrc.decoded, "ignore-scripts=true")
		require.Contains(t, npmrc.decoded, "min-release-age=7")
	})

	t.Run("error - invalid prepare data", func(t *testing.T) {
		tests := []struct {
			name    string
			mutate  func(*vm.SeedData)
			wantErr string
		}{
			{
				name:    "empty claude version",
				mutate:  func(d *vm.SeedData) { d.ClaudeCodeVersion = "" },
				wantErr: "claude code version",
			},
			{
				name:    "npm version latest",
				mutate:  func(d *vm.SeedData) { d.NpmVersion = "latest" },
				wantErr: "npm version",
			},
			{
				name:    "proxy port zero",
				mutate:  func(d *vm.SeedData) { d.ProxyPort = 0 },
				wantErr: "proxy port",
			},
			{
				name:    "bridge address not ipv4",
				mutate:  func(d *vm.SeedData) { d.BridgeAddress = "fd00::1" },
				wantErr: "bridge address",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				// given
				data := prepareData()
				tt.mutate(&data)

				// when
				_, err := vm.RenderPrepareSeed(data)

				// then
				require.ErrorIs(t, err, vm.ErrInvalidSeedData)
				require.ErrorContains(t, err, "validating prepare seed data: ")
				require.ErrorContains(t, err, tt.wantErr)
			})
		}
	})

	t.Run("happy path - stable", func(t *testing.T) {
		// given
		first := validSeedData(t)
		second := first
		second.InstanceID = "prepare-1"
		second.BuiltAt = first.BuiltAt.Add(48 * time.Hour)

		// when
		a, errA := vm.RenderPrepareSeed(first)
		b, errB := vm.RenderPrepareSeed(second)

		// then
		require.NoError(t, errA)
		require.NoError(t, errB)
		require.Equal(t, string(a.UserData), string(b.UserData))
	})
}
