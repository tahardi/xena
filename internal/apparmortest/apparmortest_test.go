package apparmortest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/tahardi/xena/internal/apparmortest"
)

func TestFileRules(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		{
			name:  "happy path - keeps absolute paths",
			lines: []string{"/dev/null rw,"},
			want:  []string{"/dev/null rw,"},
		},
		{
			name:  "happy path - keeps variable paths",
			lines: []string{"@{PROC}/@{pid}/cgroup r,"},
			want:  []string{"@{PROC}/@{pid}/cgroup r,"},
		},
		{
			name:  "happy path - keeps qualified paths",
			lines: []string{"owner @{HOME}/.config/xena/a r,", "audit /etc/b r,", "allow /etc/c r,"},
			want:  []string{"owner @{HOME}/.config/xena/a r,", "audit /etc/b r,", "allow /etc/c r,"},
		},
		{
			name:  "happy path - keeps permissions-first rules",
			lines: []string{"rw /etc/shadow,", "owner rix @{HOME}/bin/x,"},
			want:  []string{"rw /etc/shadow,", "owner rix @{HOME}/bin/x,"},
		},
		{
			name: "happy path - drops rules that are not file rules",
			lines: []string{
				"include <abstractions/base>",
				"network unix stream,",
				"dbus send",
				"path=/org/freedesktop/Notifications",
				"peer=(label=unconfined),",
				"capability sys_admin,",
			},
		},
		{
			name:  "happy path - drops paths without a trailing comma",
			lines: []string{"profile xena /usr/local/bin/xena {", "/dev/null rw"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			lines := tt.lines

			// when
			got := apparmortest.FileRules(lines)

			// then
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRulePerms(t *testing.T) {
	tests := []struct {
		name string
		rule string
		want string
	}{
		{
			name: "happy path - plain rule",
			rule: "/dev/null rw,",
			want: "rw",
		},
		{
			name: "happy path - qualified rule",
			rule: "owner @{HOME}/.cargo/bin/age-plugin-yubikey rix,",
			want: "rix",
		},
		{
			name: "happy path - named exec transition",
			rule: "/usr/bin/foo Px -> other,",
			want: "Px",
		},
		{
			name: "happy path - permissions-first rule",
			rule: "owner rw /etc/shadow,",
			want: "rw",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			rule := tt.rule

			// when
			got := apparmortest.RulePerms(rule)

			// then
			assert.Equal(t, tt.want, got)
		})
	}
}
