package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/apparmortest"
)

const profilePath = "../../deploy/apparmor/usr.local.bin.xena-vault"

func TestVaultProfile(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T, lines []string)
	}{
		{
			name: "happy path - attaches to the binary",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "profile xena-vault /usr/local/bin/xena-vault flags=(attach_disconnected) {")
			},
		},
		{
			name: "happy path - touches only what the gateway and anchorhold need",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Equal(t, []string{
					"/usr/local/bin/xena-vault mr,",
					"owner @{HOME}/.local/share/uv/tools/anchorhold/bin/anchorhold rix,",
					"owner @{HOME}/.local/share/uv/python/cpython-3.*-linux-x86_64-gnu/bin/python3.* rix,",
					"owner @{HOME}/.local/share/uv/tools/anchorhold/** mr,",
					"owner @{HOME}/.local/share/uv/python/cpython-3.*-linux-x86_64-gnu/** mr,",
					"owner @{HOME}/Documents/code/anchorhold/src/ r,",
					"owner @{HOME}/Documents/code/anchorhold/src/** r,",
					"owner @{HOME}/.config/anchorhold/config.{toml,yaml} r,",
					"owner @{HOME}/.local/state/anchorhold/ r,",
					"owner @{HOME}/.local/state/anchorhold/index.db{,-wal,-shm} rwk,",
					"owner @{HOME}/.local/state/anchorhold/models/ r,",
					"owner @{HOME}/.local/state/anchorhold/models/** r,",
					"owner @{HOME}/.cache/xena/vault/ rw,",
					"owner @{HOME}/.cache/xena/vault/** rwkl,",
					"owner @{HOME}/Documents/obsidian-vault-tech/ r,",
					"owner @{HOME}/Documents/obsidian-vault-tech/** r,",
					"owner @{HOME}/Documents/obsidian-vault-tech/Projects/** w,",
					"owner @{HOME}/.config/maple/snapshots/ w,",
					"owner @{HOME}/.config/maple/snapshots/session r,",
					"owner @{HOME}/.config/maple/snapshots/*/ w,",
					"owner @{HOME}/.config/maple/snapshots/*/** w,",
					"owner @{HOME}/.local/state/xena/ w,",
					"owner @{HOME}/.local/state/xena/vault.sock rw,",
					"owner @{HOME}/.local/state/xena/vault-budget.json rw,",
					"/var/lib/xena-desktop/ r,",
					"owner /var/lib/xena-desktop/vault-*.jsonl w,",
					"/etc/ssl/openssl.cnf r,",
					"/usr/lib/os-release r,",
					"@{PROC}/@{pid}/cgroup r,",
					"@{PROC}/@{pid}/mountinfo r,",
					"@{PROC}/sys/kernel/random/boot_id r,",
					"@{PROC}/sys/net/core/somaxconn r,",
					"@{sys}/fs/cgroup/{,**/}cpu.max r,",
					"@{sys}/devices/system/cpu/ r,",
					"@{sys}/devices/system/cpu/** r,",
					"@{sys}/class/drm/ r,",
					"@{sys}/devices/pci[0-9]*/**/{device,vendor} r,",
					"/dev/null rw,",
				}, apparmortest.FileRules(lines))
			},
		},
		{
			name: "happy path - can list every folder whose files Python imports",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, apparmortest.FileRules(lines), "owner @{HOME}/Documents/code/anchorhold/src/ r,")
			},
		},
		{
			name: "happy path - can open its index folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, apparmortest.FileRules(lines), "owner @{HOME}/.local/state/anchorhold/ r,")
			},
		},
		{
			name: "happy path - can make links in its temp folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var perms string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/.cache/xena/vault/**") {
						perms = apparmortest.RulePerms(rule)
					}
				}

				require.Contains(t, perms, "l")
			},
		},
		{
			name: "happy path - makes links only in its temp folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var links []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(apparmortest.RulePerms(rule), "l") {
						links = append(links, rule)
					}
				}

				require.Equal(t, []string{"owner @{HOME}/.cache/xena/vault/** rwkl,"}, links)
			},
		},
		{
			name: "happy path - writes vault notes only under the tech vault's Projects",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var writes []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(apparmortest.RulePerms(rule), "w") && strings.Contains(rule, "obsidian-vault") {
						writes = append(writes, rule)
					}
				}

				require.Equal(t, []string{"owner @{HOME}/Documents/obsidian-vault-tech/Projects/** w,"}, writes)
			},
		},
		{
			name: "happy path - reads CPU info only to size the model's thread pools",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var cpu []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/devices/system/cpu") {
						cpu = append(cpu, rule)
					}
				}

				require.Equal(t, []string{
					"@{sys}/devices/system/cpu/ r,",
					"@{sys}/devices/system/cpu/** r,",
				}, cpu)
			},
		},
		{
			name: "happy path - reads the search model without writing it",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var models []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "/.local/state/anchorhold/models") {
						models = append(models, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.local/state/anchorhold/models/ r,",
					"owner @{HOME}/.local/state/anchorhold/models/** r,",
				}, models)
			},
		},
		{
			name: "happy path - reads the session file and writes snapshots only in session folders",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var snapshots []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "maple") {
						snapshots = append(snapshots, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.config/maple/snapshots/ w,",
					"owner @{HOME}/.config/maple/snapshots/session r,",
					"owner @{HOME}/.config/maple/snapshots/*/ w,",
					"owner @{HOME}/.config/maple/snapshots/*/** w,",
				}, snapshots)
			},
		},
		{
			name: "happy path - keeps its write budget in its own state folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var state []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.Contains(rule, "state/xena") {
						state = append(state, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.local/state/xena/ w,",
					"owner @{HOME}/.local/state/xena/vault.sock rw,",
					"owner @{HOME}/.local/state/xena/vault-budget.json rw,",
				}, state)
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
			name: "happy path - has no dbus rules",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					require.False(t, strings.HasPrefix(line, "dbus"), "dbus rule: %s", line)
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
