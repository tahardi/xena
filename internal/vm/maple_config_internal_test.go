package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	mapleConfigWithRemote = `{"worktreesDir": "/home/dev/wts", "projects": [{"name": "xena"}], ` +
		`"remote": {"host": "xena-dev"}}`
	mapleConfigNoRemote = `{"worktreesDir": "/home/dev/wts", "projects": [{"name": "xena"}]}`
	mapleConfigCall     = "agent maple-config-put"
)

func writeMapleConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestMapleVMConfig(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		missing    bool
		want       string
		wantErr    error
		wantPrefix string
	}{
		{name: "happy path - drops remote", content: mapleConfigWithRemote, want: mapleConfigNoRemote},
		{name: "happy path - no remote", content: mapleConfigNoRemote, want: mapleConfigNoRemote},
		{
			name:       "error - missing file",
			missing:    true,
			wantErr:    fs.ErrNotExist,
			wantPrefix: "reading maple vm config: ",
		},
		{name: "error - not json", content: "nope", wantPrefix: "parsing maple vm config: "},
		{name: "error - not an object", content: "[]", wantPrefix: "parsing maple vm config: "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "config.json")
			if !tt.missing {
				path = writeMapleConfig(t, tt.content)
			}

			// when
			got, err := mapleVMConfig(path)

			// then
			requireErr(t, err, tt.wantErr, tt.wantPrefix)

			if tt.want == "" {
				return
			}

			require.True(t, json.Valid(got))
			require.JSONEq(t, tt.want, string(got))
			require.True(t, strings.HasSuffix(string(got), "\n"))
		})
	}
}

func TestPushMapleConfig(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		missing    bool
		responses  []response
		wantStdin  string
		wantOut    string
		wantPrefix string
	}{
		{
			name:      "happy path - sends the config without remote",
			content:   mapleConfigWithRemote,
			responses: []response{{Match: mapleConfigCall}},
			wantStdin: mapleConfigNoRemote,
		},
		{
			name:    "happy path - missing desktop file skips",
			missing: true,
			wantOut: "no Maple VM config at ",
		},
		{
			name:       "error - agent fails",
			content:    mapleConfigWithRemote,
			responses:  []response{{Match: mapleConfigCall, Err: errFake}},
			wantPrefix: "pushing maple config: ",
		},
		{
			name:       "error - not json",
			content:    "nope",
			wantPrefix: "parsing maple vm config: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "config.json")
			if !tt.missing {
				path = writeMapleConfig(t, tt.content)
			}

			fake := newFakeExec(t, tt.responses)
			out := &bytes.Buffer{}

			// when
			err := PushMapleConfig(context.Background(), fakeAgent{exec: fake}, path, out, slog.New(slog.DiscardHandler))

			// then
			requireErr(t, err, nil, tt.wantPrefix)

			if tt.responses == nil {
				require.Empty(t, fake.lines())
			} else {
				require.Equal(t, []string{mapleConfigCall}, fake.lines())
			}

			if tt.wantStdin != "" {
				stdins := fake.stdinOf(mapleConfigCall)
				require.Len(t, stdins, 1)
				require.JSONEq(t, tt.wantStdin, stdins[0])
			}

			if tt.wantOut != "" {
				require.Contains(t, out.String(), tt.wantOut+path)
			}
		})
	}
}
