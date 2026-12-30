package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/logs"
)

func TestTokens_Run(t *testing.T) {
	const leaked = "example-value-4d2e"
	entry := func(name, rotated, extra string) string {
		return "  - name: " + name + "\n" +
			"    service: github\n" +
			"    stored: secrets:" + name + "\n" +
			"    rotated: " + rotated + "\n" +
			"    rotation_days: 90\n" +
			"    rotate: Make a new one.\n" + extra
	}
	inventory := func(entries ...string) string {
		return "version: 1\nentries:\n" + strings.Join(entries, "")
	}
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)

	tests := []struct {
		name      string
		inventory string
		noFile    bool
		home      map[string]string
		homeDirs  []string
		want      []string
		fix       string
		messages  []string
		wantErr   error
		errText   string
	}{
		{
			name:      "happy path - nothing due",
			inventory: inventory(entry("fresh", "2026-12-01", "")),
			want:      []string{},
		},
		{
			name:    "happy path - no inventory file",
			noFile:  true,
			wantErr: ErrSkipped,
			errText: "reading token inventory",
		},
		{
			name:      "error - overdue",
			inventory: inventory(entry("old", "2026-08-01", "")),
			want:      []string{logs.SeverityHigh},
			messages:  []string{"old", "2026-10-30"},
			fix:       "Make a new one.",
		},
		{
			name:      "error - near expiry",
			inventory: inventory(entry("soon", "2026-10-01", "")),
			want:      []string{logs.SeverityMedium},
			messages:  []string{"soon", "2026-12-30"},
		},
		{
			name:      "error - uncapped spend",
			inventory: inventory(entry("cloud", "2026-12-01", "    can_spend: true\n")),
			want:      []string{logs.SeverityHigh},
			messages:  []string{"cloud"},
		},
		{
			name:      "error - unlisted token file",
			inventory: inventory(entry("fresh", "2026-12-01", "")),
			home:      map[string]string{".git-credentials": "https://example:" + leaked + "@github.com\n"},
			want:      []string{logs.SeverityHigh},
			messages:  []string{"token file ~/.git-credentials is"},
		},
		{
			name:      "error - unreadable token file",
			inventory: inventory(entry("fresh", "2026-12-01", "")),
			homeDirs:  []string{".netrc"},
			errText:   "reading token files",
		},
		{
			name:      "error - malformed inventory",
			inventory: "version: 1\nentries: [\n",
			errText:   "reading token inventory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			home := t.TempDir()
			path := filepath.Join(dir, "inventory.yaml")
			if !tt.noFile {
				writeFiles(t, dir, map[string]string{"inventory.yaml": tt.inventory})
			}
			writeFiles(t, home, tt.home)
			for _, d := range tt.homeDirs {
				require.NoError(t, os.MkdirAll(filepath.Join(home, d), 0o700))
			}
			check := NewTokens(path, home, func() time.Time { return now })

			// when
			findings, err := check.Run(t.Context())

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NotErrorIs(t, err, ErrSkipped)
			}
			if tt.errText != "" {
				require.ErrorContains(t, err, tt.errText)
			}
			if tt.wantErr == nil && tt.errText == "" {
				require.NoError(t, err)
			}

			require.Equal(t, "tokens", check.Name())
			if tt.want != nil {
				require.Equal(t, tt.want, severities(findings))
			}
			for _, f := range findings {
				require.NotContains(t, f.Message, leaked)
				require.NotContains(t, f.Fix, leaked)
			}
			for _, m := range tt.messages {
				require.Contains(t, findings[0].Message, m)
			}
			if tt.fix != "" {
				require.Contains(t, findings[0].Fix, tt.fix)
			}
		})
	}
}
