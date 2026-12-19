package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/apparmortest"
)

const profilePath = "../../deploy/apparmor/usr.local.bin.xena-tokend"

func TestTokendProfile(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T, lines []string)
	}{
		{
			name: "happy path - attaches to the binary and to disconnected paths",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "profile xena-tokend /usr/local/bin/xena-tokend flags=(attach_disconnected) {")
			},
		},
		{
			name: "happy path - runs children under the profile",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, want := range []string{
					"/usr/bin/age rix,",
					"owner @{HOME}/.cargo/bin/age-plugin-yubikey rix,",
					"/usr/bin/ssh rix,",
					"/usr/bin/notify-send rix,",
				} {
					require.Contains(t, lines, want)
				}
			},
		},
		{
			name: "happy path - writes only to dev null, its terminal, the pcscd socket, and its two sockets",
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
					"/run/xena-proxy/tokend.sock rw,",
					"owner @{HOME}/.local/state/xena/secrets.sock rw,",
				}, writes)
			},
		},
		{
			name: "happy path - reads only the xena files the daemon uses",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var xenaRules []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/xena/") {
						xenaRules = append(xenaRules, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.config/xena/github-app.yaml r,",
					"owner @{HOME}/.config/xena/age-identities.txt r,",
					"owner @{HOME}/.config/xena/automation_ed25519{,.pub,-cert.pub} r,",
					"owner @{HOME}/.config/xena/known_hosts r,",
					"owner @{HOME}/.local/share/xena/secrets/{github-app-key,vm-disk-key,jira-bot-token}.age r,",
					"/usr/local/share/xena/config/vm.yaml r,",
					"owner @{HOME}/.local/state/xena/secrets.sock rw,",
				}, xenaRules)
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
			name: "happy path - uses only inet, inet6, and unix networks",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var networks []string
				for _, line := range lines {
					if strings.HasPrefix(line, "network") {
						networks = append(networks, line)
					}
				}

				require.Equal(t, []string{
					"network inet stream,",
					"network inet6 stream,",
					"network inet dgram,",
					"network inet6 dgram,",
					"network unix stream,",
				}, networks)
			},
		},
		{
			name: "happy path - cannot leave its cgroup slice",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var execs []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(apparmortest.RulePerms(rule), "x") {
						execs = append(execs, rule)
					}

					if strings.Contains(rule, "/fs/cgroup/") {
						require.Equal(t, "r", apparmortest.RulePerms(rule), "cgroup rule allows more than reading: %s", rule)
					}
				}

				require.Equal(t, []string{
					"/usr/bin/age rix,",
					"owner @{HOME}/.cargo/bin/age-plugin-yubikey rix,",
					"/usr/bin/ssh rix,",
					"/usr/bin/notify-send rix,",
				}, execs)

				for _, line := range lines {
					require.NotContains(t, line, "systemd", "rule reaches systemd: %s", line)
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

				for _, line := range lines {
					require.NotContains(t, line, "peer=(name=")
				}
			},
		},
		{
			name: "happy path - has one dbus rule and it only sends",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var rules []string
				for _, line := range lines {
					if strings.HasPrefix(line, "dbus") {
						rules = append(rules, line)
					}
				}

				require.Equal(t, []string{"dbus send"}, rules)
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
			name: "happy path - has no deny rules",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					require.False(t, strings.HasPrefix(line, "deny"), "deny rule hides denials: %s", line)
				}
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
