package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/apparmortest"
)

const profilePath = "../../deploy/apparmor/usr.local.bin.xena-prompt"

func TestPromptProfile(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T, lines []string)
	}{
		{
			name: "happy path - attaches to the binary and to disconnected paths",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "profile xena-prompt /usr/local/bin/xena-prompt flags=(attach_disconnected) {")
			},
		},
		{
			name: "happy path - writes only to dev null, its controlling terminal, the pcscd socket, and the prompt socket",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var writes []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.ContainsAny(apparmortest.RulePerms(rule), "wakl") {
						writes = append(writes, rule)
					}
				}

				require.Equal(t, []string{
					"/dev/null rw,",
					"/dev/tty rw,",
					"/run/pcscd/pcscd.comm rw,",
					"/run/xena-proxy/prompt.sock rw,",
				}, writes)
			},
		},
		{
			name: "happy path - runs only age, the yubikey plugin, notify-send, and zenity",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var execs []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(apparmortest.RulePerms(rule), "x") {
						execs = append(execs, rule)
					}
				}

				require.Equal(t, []string{
					"/usr/bin/age rix,",
					"owner @{HOME}/.cargo/bin/age-plugin-yubikey rix,",
					"/usr/bin/notify-send rix,",
					"/usr/bin/zenity rix,",
				}, execs)
			},
		},
		{
			name: "happy path - reads only the xena files the service uses",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var xenaRules []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/xena/") {
						xenaRules = append(xenaRules, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.config/xena/age-identities.txt r,",
					"owner @{HOME}/.local/share/xena/secrets/touch-check.age r,",
					"/usr/local/share/xena/config/vm.yaml r,",
				}, xenaRules)
			},
		},
		{
			name: "happy path - follows the dated alert files",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/var/lib/xena-watch/ r,")
				require.Contains(t, lines, "/var/lib/xena-watch/alerts-*.jsonl r,")
			},
		},
		{
			name: "happy path - reads keyboard layouts for the dialog",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/usr/share/xkeyboard-config-2/** r,")
			},
		},
		{
			name: "happy path - reads the vulkan driver lists",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/etc/vulkan/{icd.d,{explicit,implicit}_layer.d}/{,*.json} r,")
				require.Contains(t, lines, "/usr/share/vulkan/{icd.d,{explicit,implicit}_layer.d}/{,*.json} r,")
				require.NotContains(t, lines, "include <abstractions/vulkan>")
			},
		},
		{
			name: "happy path - reads nvidia app profiles",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/etc/nvidia/nvidia-application-profiles* r,")
				require.Contains(t, lines, "/usr/share/nvidia/nvidia-application-profiles* r,")
				require.Contains(t, lines, "owner @{HOME}/.nv/nvidia-application-profiles* r,")
				require.NotContains(t, lines, "include <abstractions/nvidia>")
			},
		},
		{
			name: "happy path - reads its own name and command line",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "owner @{PROC}/@{pid}/{comm,cmdline} r,")
			},
		},
		{
			name: "happy path - reads snap desktop icons",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/var/lib/snapd/desktop/icons/{,**} r,")
			},
		},
		{
			name: "happy path - asks the bus for activatable names and the accessibility bus",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, want := range []string{
					"member=ListActivatableNames",
					"interface=org.a11y.Bus",
					"member=GetAddress",
					"path=/org/a11y/bus",
				} {
					require.Contains(t, lines, want)
				}
			},
		},
		{
			name: "happy path - reads cgroup limits for the go runtime",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, want := range []string{
					"@{PROC}/@{pid}/cgroup r,",
					"@{PROC}/@{pid}/mountinfo r,",
					"@{sys}/fs/cgroup/{,**/}cpu.max r,",
				} {
					require.Contains(t, lines, want)
				}

				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/fs/cgroup/") {
						require.Equal(t, "r", apparmortest.RulePerms(rule), "cgroup rule allows more than reading: %s", rule)
					}
				}
			},
		},
		{
			name: "happy path - runs no child outside the profile",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, rule := range apparmortest.FileRules(lines) {
					require.NotRegexp(t, `[uUpPcC]i?x`, apparmortest.RulePerms(rule), "child escapes the profile: %s", rule)
				}
			},
		},
		{
			name: "happy path - uses only unix sockets",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var networks []string
				for _, line := range lines {
					if strings.HasPrefix(line, "network") {
						networks = append(networks, line)
					}
				}

				require.Equal(t, []string{"network unix stream,"}, networks)
			},
		},
		{
			name: "happy path - sends desktop notifications",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, want := range []string{
					"dbus send",
					"bus=session",
					"path=/org/freedesktop/Notifications",
					"interface=org.freedesktop.Notifications",
					"member={GetCapabilities,GetServerInformation,Notify}",
					"peer=(label=unconfined),",
				} {
					require.Contains(t, lines, want)
				}
			},
		},
		{
			name: "happy path - addresses dbus peers by label",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					require.NotContains(t, line, "peer=(name=")
				}
			},
		},
		{
			name: "happy path - every dbus rule only sends",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					rule := strings.TrimPrefix(strings.TrimPrefix(line, "audit "), "allow ")
					if strings.HasPrefix(rule, "dbus") {
						require.Equal(t, "dbus send", line)
					}
				}
			},
		},
		{
			name: "happy path - grants no capabilities",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					require.False(t, strings.HasPrefix(line, "capability"), "capability rule: %s", line)
				}
			},
		},
		{
			name: "happy path - leaves out the consoles abstraction",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.NotContains(t, lines, "include <abstractions/consoles>")
			},
		},
		{
			name: "happy path - leaves out the gnome abstraction",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.NotContains(t, lines, "include <abstractions/gnome>")
			},
		},
		{
			name: "happy path - denies only the probes the dialogs work without",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var denies []string
				for i, line := range lines {
					if !strings.HasPrefix(line, "deny") {
						continue
					}

					rule := line
					for j := i + 1; !strings.HasSuffix(rule, ","); j++ {
						rule += " " + lines[j]
					}
					denies = append(denies, rule)
				}

				require.Equal(t, []string{
					"deny dbus send bus=accessibility path=/org/a11y/atspi/accessible/root " +
						"interface=org.a11y.atspi.Socket member=Embed,",
					"deny dbus send bus=accessibility path=/org/a11y/atspi/accessible/root " +
						"interface=org.freedesktop.DBus.Properties member=Set,",
					"deny dbus send bus=accessibility path=/org/a11y/atspi/registry " +
						"interface=org.a11y.atspi.Registry member=GetRegisteredEvents,",
					"deny dbus send bus=session path=/org/freedesktop/portal/desktop " +
						"interface=org.freedesktop.host.portal.Registry member=Register,",
					"deny dbus send bus=session path=/org/freedesktop/portal/desktop " +
						"interface=org.freedesktop.portal.Inhibit member={CreateMonitor,StateChanged},",
					"deny dbus send bus=session path=/org/freedesktop/portal/desktop/request/** " +
						"interface=org.freedesktop.portal.Request member=Response,",
					"deny dbus send bus=session path=/org/freedesktop/portal/desktop/session/** " +
						"interface=org.freedesktop.portal.Session member=Close,",
					"deny dbus send bus=session path=/org/gtk/vfs/mounttracker " +
						"interface=org.gtk.vfs.MountTracker member=ListMountableInfo,",
					"deny / r,",
				}, denies)
			},
		},
		{
			name: "happy path - reads the desktop theme from the portal",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				profile := strings.Join(lines, " ")
				for _, want := range []string{
					"dbus send bus=session path=/org/freedesktop/portal/desktop " +
						"interface=org.freedesktop.portal.Settings member={Read,ReadAll} peer=(label=unconfined),",
					"dbus send bus=session path=/org/freedesktop/portal/desktop " +
						"interface=org.freedesktop.DBus.Properties member={Get,GetAll} peer=(label=unconfined),",
				} {
					require.Contains(t, profile, want)
				}
			},
		},
		{
			name: "happy path - reads the cpu cache and topology layout",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "@{sys}/devices/system/cpu/cpu[0-9]*/cache/index[0-9]*/{id,level} r,")
				require.Contains(t, lines, "@{sys}/devices/system/cpu/cpu[0-9]*/topology/physical_package_id r,")
			},
		},
		{
			name: "happy path - compiles",
			check: func(t *testing.T, _ []string) {
				t.Helper()

				apparmortest.RequireCompiles(t, profilePath)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			lines := apparmortest.ReadLines(t, profilePath)

			// when
			check := tt.check

			// then
			check(t, lines)
		})
	}
}
