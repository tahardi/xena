package audit

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vmexec"
)

func TestPlugins_Run(t *testing.T) {
	const (
		dotclaude = "/home/example/Documents/code/dotclaude"
		desktop   = "python3 " + dotclaude + "/scripts/check_plugins.py --allowlist " + dotclaude +
			"/plugins.yaml --scope desktop"
		clean = `{"version": 1, "scope": "desktop", "drift": [], "warnings": []}`
		drift = `{"version": 1, "scope": "desktop", "drift": [` +
			`{"kind": "version", "name": "caveman", "want": "1.2.0", "got": "1.1.0"}], "warnings": []}`
		vmClean = `{"version": 1, "scope": "vm", "drift": [], "warnings": []}`
		vmDrift = `{"version": 1, "scope": "vm", "drift": [` +
			`{"kind": "unlisted-plugin", "name": "stray", "want": "", "got": "0.1.0"}], "warnings": []}`
		vmWarn = `{"version": 1, "scope": "vm", "drift": [], "warnings": [` +
			`{"kind": "missing-mcp", "name": "anchorhold", "want": "anchorhold mcp", "got": ""}]}`
	)
	healthy := fakeResult{out: "ok\n"}
	escaped := `{"version": 1, "scope": "vm", "drift": [` +
		`{"kind": "version\u001b[2J", "name": "evil\u001b[31m", "want": "", "got": ""}], "warnings": []}`
	items := make([]string, 0, 150)
	for i := range 150 {
		items = append(items, fmt.Sprintf(`{"kind": "version", "name": "p%d", "want": "1", "got": "2"}`, i))
	}
	flood := `{"version": 1, "scope": "vm", "drift": [` + strings.Join(items, ",") + `], "warnings": []}`

	tests := []struct {
		name      string
		dotclaude string
		desktop   fakeResult
		vm        vmexec.Runner
		want      []string
		count     int
		messages  []string
		wantErr   error
		errText   string
	}{
		{
			name:      "happy path - both clean",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: vmClean}},
			want:      []string{},
		},
		{
			name:    "happy path - no dotclaude configured",
			want:    []string{},
			wantErr: ErrSkipped,
		},
		{
			name:      "error - desktop drift",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: drift, err: errBroken},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: vmClean}},
			want:      []string{logs.SeverityMedium},
			messages:  []string{"desktop", "caveman", "version"},
		},
		{
			name:      "error - vm drift",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: vmDrift}},
			want:      []string{logs.SeverityMedium},
			messages:  []string{"vm", "stray", "unlisted-plugin"},
		},
		{
			name:      "happy path - vm warning",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: vmWarn}},
			want:      []string{logs.SeverityLow},
			messages:  []string{"vm", "anchorhold", "missing-mcp"},
		},
		{
			name:      "happy path - vm down",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: drift, err: errBroken},
			vm:        fakeVM{"health": {err: errBroken}},
			want:      []string{logs.SeverityMedium},
			wantErr:   ErrSkipped,
			errText:   "reading vm plugins",
		},
		{
			name:      "happy path - no vm runner",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: drift, err: errBroken},
			want:      []string{logs.SeverityMedium},
			wantErr:   ErrSkipped,
			errText:   "reading vm plugins",
		},
		{
			name:      "error - unparsable desktop reply",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: "check_plugins: reading allowlist: no yaml", err: errBroken},
			errText:   `parsing desktop plugin check: "check_plugins: reading allowlist: no yaml"`,
		},
		{
			name:      "error - empty desktop reply",
			dotclaude: dotclaude,
			desktop:   fakeResult{},
			errText:   `parsing desktop plugin check: "": the plugin checker printed nothing`,
		},
		{
			name:      "error - desktop checker did not start",
			dotclaude: dotclaude,
			desktop:   fakeResult{err: errBroken},
			wantErr:   ErrSkipped,
			errText:   "reading desktop plugins",
		},
		{
			name:      "error - unparsable vm reply",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: ""}},
			errText:   "parsing vm plugin check: the plugin checker printed nothing; a vm built before python3-yaml",
		},
		{
			name:      "error - vm guard fails",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {err: errBroken}},
			want:      []string{},
			errText:   "reading vm plugins",
		},
		{
			name:      "error - escape characters in a vm report",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: escaped}},
			want:      []string{logs.SeverityMedium},
			messages:  []string{`evil\x1b[31m`},
		},
		{
			name:      "error - too many vm items",
			dotclaude: dotclaude,
			desktop:   fakeResult{out: clean},
			vm:        fakeVM{"health": healthy, "guard plugins-check": {out: flood}},
			count:     maxPluginItems + 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			check := NewPlugins(fakeCommander{desktop: tt.desktop}, tt.vm, tt.dotclaude)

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

			require.Equal(t, "plugins", check.Name())
			if tt.want != nil {
				require.Equal(t, tt.want, severities(findings))
			}
			if tt.count != 0 {
				require.Len(t, findings, tt.count)
				require.Contains(t, findings[len(findings)-1].Message, "50 more")
			}
			for _, f := range findings {
				require.Contains(t, f.Fix, "check_plugins.py")
				require.NotContains(t, f.Message, "\x1b")
			}
			for _, m := range tt.messages {
				require.Contains(t, findings[0].Message, m)
			}
		})
	}
}
