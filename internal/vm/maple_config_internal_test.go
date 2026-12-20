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
	mapleHostConfig = `{"vaultDir": "/home/bear/vault", "projects": [{"name": "xena"}], ` +
		`"remote": {"host": "xena-dev"}}`
	mapleOverlayConfig = `{"vaultDir": "/home/dev/vault", "remote": {"host": "xena-dev"}}`
	mapleMergedConfig  = `{"vaultDir": "/home/dev/vault", "projects": [{"name": "xena"}]}`
	mapleConfigCall    = "agent maple-config-put"
)

func writeMapleConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func mapleConfigPaths(t *testing.T, host, overlay string, hostMissing, overlayMissing bool) (string, string) {
	t.Helper()

	hostPath := filepath.Join(t.TempDir(), "config.json")
	if !hostMissing {
		hostPath = writeMapleConfig(t, host)
	}

	overlayPath := filepath.Join(t.TempDir(), "config.json")
	if !overlayMissing {
		overlayPath = writeMapleConfig(t, overlay)
	}

	return hostPath, overlayPath
}

func TestMapleVMConfig(t *testing.T) {
	tests := []struct {
		name           string
		host           string
		overlay        string
		hostMissing    bool
		overlayMissing bool
		want           string
		wantErr        error
		wantPrefix     string
	}{
		{
			name:    "happy path - overlay key replaces host key",
			host:    mapleHostConfig,
			overlay: mapleOverlayConfig,
			want:    mapleMergedConfig,
		},
		{
			name:    "happy path - nested object replaced whole",
			host:    `{"jira": {"a": 1, "b": 2}}`,
			overlay: `{"jira": {"a": 3}}`,
			want:    `{"jira": {"a": 3}}`,
		},
		{
			name:    "happy path - drops remote from overlay",
			host:    `{"projects": []}`,
			overlay: `{"remote": {"host": "xena-dev"}}`,
			want:    `{"projects": []}`,
		},
		{
			name:    "happy path - drops remote from host",
			host:    `{"projects": [], "remote": {"host": "xena-dev"}}`,
			overlay: `{}`,
			want:    `{"projects": []}`,
		},
		{
			name:    "happy path - drops base from overlay",
			host:    `{"projects": []}`,
			overlay: `{"base": "~/.config/maple/config.json"}`,
			want:    `{"projects": []}`,
		},
		{
			name:    "happy path - drops base from host",
			host:    `{"projects": [], "base": "~/.config/maple/config.json"}`,
			overlay: `{}`,
			want:    `{"projects": []}`,
		},
		{
			name:        "error - host missing",
			overlay:     mapleOverlayConfig,
			hostMissing: true,
			wantErr:     fs.ErrNotExist,
			wantPrefix:  "reading maple config: ",
		},
		{
			name:           "error - overlay missing",
			host:           mapleHostConfig,
			overlayMissing: true,
			wantErr:        fs.ErrNotExist,
			wantPrefix:     "reading maple vm config: ",
		},
		{
			name:       "error - host not json",
			host:       "nope",
			overlay:    mapleOverlayConfig,
			wantPrefix: "parsing maple config: ",
		},
		{
			name:       "error - overlay not json",
			host:       mapleHostConfig,
			overlay:    "nope",
			wantPrefix: "parsing maple vm config: ",
		},
		{
			name:       "error - host not an object",
			host:       "[]",
			overlay:    mapleOverlayConfig,
			wantPrefix: "parsing maple config: ",
		},
		{
			name:       "error - host null",
			host:       "null",
			overlay:    mapleOverlayConfig,
			wantErr:    errNotJSONObject,
			wantPrefix: "parsing maple config: ",
		},
		{
			name:       "error - overlay null",
			host:       mapleHostConfig,
			overlay:    "null",
			wantErr:    errNotJSONObject,
			wantPrefix: "parsing maple vm config: ",
		},
		{
			name:       "error - overlay not an object",
			host:       mapleHostConfig,
			overlay:    "[]",
			wantPrefix: "parsing maple vm config: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			hostPath, overlayPath := mapleConfigPaths(t, tt.host, tt.overlay, tt.hostMissing, tt.overlayMissing)

			// when
			got, err := mapleVMConfig(hostPath, overlayPath)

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
		name           string
		host           string
		overlay        string
		hostMissing    bool
		overlayMissing bool
		responses      []response
		wantStdin      string
		wantOut        string
		wantPrefix     string
	}{
		{
			name:      "happy path - sends the merged config without remote",
			host:      mapleHostConfig,
			overlay:   mapleOverlayConfig,
			responses: []response{{Match: mapleConfigCall}},
			wantStdin: mapleMergedConfig,
		},
		{
			name:        "happy path - host missing skips",
			overlay:     mapleOverlayConfig,
			hostMissing: true,
			wantOut:     "no Maple config at ",
		},
		{
			name:           "happy path - overlay missing skips",
			host:           mapleHostConfig,
			overlayMissing: true,
			wantOut:        "no Maple VM config at ",
		},
		{
			name:       "error - agent fails",
			host:       mapleHostConfig,
			overlay:    mapleOverlayConfig,
			responses:  []response{{Match: mapleConfigCall, Err: errFake}},
			wantPrefix: "pushing maple config: ",
		},
		{
			name:       "error - not json",
			host:       mapleHostConfig,
			overlay:    "nope",
			wantPrefix: "parsing maple vm config: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			hostPath, overlayPath := mapleConfigPaths(t, tt.host, tt.overlay, tt.hostMissing, tt.overlayMissing)

			fake := newFakeExec(t, tt.responses)
			out := &bytes.Buffer{}

			// when
			err := PushMapleConfig(
				context.Background(),
				fakeAgent{exec: fake},
				hostPath,
				overlayPath,
				out,
				slog.New(slog.DiscardHandler),
			)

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

			missing := overlayPath
			if tt.hostMissing {
				missing = hostPath
			}

			if tt.wantOut != "" {
				require.Contains(t, out.String(), tt.wantOut+missing)
			}
		})
	}
}

func TestMachine_RefreshMaple(t *testing.T) {
	const (
		hostWithRepo   = `{"projects": [{"name": "maple", "repo": "tahardi/maple"}], "remote": {"host": "xena-dev"}}`
		mergedWithRepo = `{"vaultDir": "/home/dev/vault", "projects": [{"name": "maple", "repo": "tahardi/maple"}]}`
		wantSkip       = "the vm is not running, so its Maple config and repos were not refreshed"
	)

	tests := []struct {
		name        string
		state       string
		stateErr    bool
		host        string
		hostMissing bool
		repos       []string
		responses   []response
		wantCalls   []string
		wantStdin   string
		wantOut     string
		wantErr     error
		wantPrefix  string
		wantText    []string
	}{
		{
			name:      "happy path - running vm gets the merged config and missing repos",
			state:     StateRunning,
			host:      hostWithRepo,
			responses: []response{{Match: mapleConfigCall}, {Match: cloneMaple}},
			wantCalls: []string{stateCall, mapleConfigCall, cloneMaple},
			wantStdin: mergedWithRepo,
		},
		{
			name:      "happy path - idle vm counts as running",
			state:     stateIdle,
			host:      hostWithRepo,
			responses: []response{{Match: mapleConfigCall}, {Match: cloneMaple}},
			wantCalls: []string{stateCall, mapleConfigCall, cloneMaple},
			wantStdin: mergedWithRepo,
		},
		{
			name:      "happy path - vm off skips",
			state:     "shut off",
			host:      hostWithRepo,
			wantCalls: []string{stateCall},
			wantOut:   wantSkip,
		},
		{
			name:      "happy path - no vm skips",
			state:     "undefined",
			host:      hostWithRepo,
			wantCalls: []string{stateCall},
			wantOut:   wantSkip,
		},
		{
			name:        "happy path - missing desktop config skips the push",
			state:       StateRunning,
			hostMissing: true,
			wantCalls:   []string{stateCall},
			wantOut:     "so the VM keeps its own",
		},
		{
			name:      "happy path - maple project clone fails only warns",
			state:     StateRunning,
			host:      hostWithRepo,
			responses: []response{{Match: mapleConfigCall}, {Match: cloneMaple, Err: errFake}},
			wantCalls: []string{stateCall, mapleConfigCall, cloneMaple},
			wantOut:   "skipping a repo from the Maple config",
		},
		{
			name:       "error - push fails",
			state:      StateRunning,
			host:       hostWithRepo,
			responses:  []response{{Match: mapleConfigCall, Err: errFake}, {Match: cloneMaple}},
			wantCalls:  []string{stateCall, mapleConfigCall, cloneMaple},
			wantErr:    errFake,
			wantPrefix: "pushing maple config: ",
		},
		{
			name:       "error - clone fails",
			state:      StateRunning,
			host:       hostWithRepo,
			repos:      []string{"tahardi/xena"},
			responses:  []response{{Match: mapleConfigCall}, {Match: cloneXena, Err: errFake}},
			wantCalls:  []string{stateCall, mapleConfigCall, cloneXena},
			wantErr:    errFake,
			wantPrefix: "cloning tahardi/xena: ",
		},
		{
			name:      "error - push and clone both fail",
			state:     StateRunning,
			host:      hostWithRepo,
			repos:     []string{"tahardi/xena"},
			responses: []response{{Match: mapleConfigCall, Err: errFake}, {Match: cloneXena, Err: errFake}},
			wantCalls: []string{stateCall, mapleConfigCall, cloneXena},
			wantErr:   errFake,
			wantText:  []string{"pushing maple config: ", "cloning tahardi/xena: "},
		},
		{
			name:       "error - state fails",
			stateErr:   true,
			host:       hostWithRepo,
			wantCalls:  []string{stateCall},
			wantErr:    errFake,
			wantPrefix: "reading vm state: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			hostPath, overlayPath := mapleConfigPaths(t, tt.host, mapleOverlayConfig, tt.hostMissing, false)
			t.Setenv("XENA_MAPLE_CONFIG", hostPath)
			t.Setenv("XENA_MAPLE_VM_CONFIG", overlayPath)

			stateResp := response{Match: stateCall, Out: tt.state + "\n"}
			if tt.stateErr {
				stateResp = response{Match: stateCall, Err: errFake}
			}

			fake := newFakeExec(t, append([]response{stateResp}, tt.responses...))
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})
			out := &bytes.Buffer{}

			// when
			err := m.RefreshMaple(context.Background(), fakeAgent{exec: fake}, tt.repos, out)

			// then
			requireErr(t, err, tt.wantErr, tt.wantPrefix)
			require.Equal(t, tt.wantCalls, fake.lines())

			for _, text := range tt.wantText {
				require.Contains(t, err.Error(), text)
			}

			if tt.wantStdin != "" {
				stdins := fake.stdinOf(mapleConfigCall)
				require.Len(t, stdins, 1)
				require.JSONEq(t, tt.wantStdin, stdins[0])
			}

			if tt.wantOut != "" {
				require.Contains(t, out.String(), tt.wantOut)
			}
		})
	}
}
