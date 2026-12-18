package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/config"
)

const (
	updateBuiltAt = "2026-11-02T00:00:00Z"
	stageDir      = "/run/xena-update"
	rebuildSteps  = "xena vm stop\nxena vm destroy\nmake vm\n"
)

var wantReloads = []string{
	"exec /usr/bin/systemctl daemon-reload",
	"exec /usr/bin/systemctl --user --machine=dev@ daemon-reload",
	"exec /usr/sbin/sysctl --system",
	"exec /usr/sbin/apparmor_parser -r /etc/apparmor.d/bwrap",
	"exec /usr/bin/systemctl restart systemd-resolved",
	"exec /usr/bin/systemctl reload-or-restart ssh",
}

func newUpdateFixture(t *testing.T) (*Machine, []writeFile) {
	t.Helper()

	configDir := t.TempDir()
	t.Setenv("XENA_CONFIG_DIR", configDir)
	t.Setenv("XENA_STATE_DIR", t.TempDir())

	keys := writeKeyFiles(t)
	automation := "ssh-ed25519 " + ed25519Blob(t, "ssh-ed25519", nil) + " xena-automation"
	automationPath := filepath.Join(configDir, "automation_ed25519.pub")
	require.NoError(t, os.WriteFile(automationPath, []byte(automation+"\n"), 0o600))
	require.NoError(t, recordBuildTime(mustParseTime(t, updateBuiltAt)))

	m := newTestMachine(t, newFakeExec(t, nil), &fakeSecrets{}, &fakeRotator{})
	m.interactiveKey, m.backupKey, m.carryKey = keys[0], keys[1], keys[2]

	touch, err := m.readTouchKeys()
	require.NoError(t, err)

	data := NewSeedData(m.config, touch[0], touch[1], touch[2], automation, mustParseTime(t, updateBuiltAt))
	seed, err := RenderSeed(data)
	require.NoError(t, err)

	files, err := parseWriteFiles(seed.UserData)
	require.NoError(t, err)

	return m, files
}

func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)

	return parsed
}

func execResponses(status string) []response {
	return []response{
		{Match: agentCall(`{"execute":"guest-exec",`), Out: execStarted},
		{Match: agentCall(execStatus), Out: status},
	}
}

func filePassResponses(files []writeFile, failInstall bool) []response {
	responses := []response{{Match: agentCall(infoCall), Out: guestInfo("", "")}}
	responses = append(responses, execResponses(execExitsZero)...)

	for i, file := range files {
		open := `{"execute":"guest-file-open","arguments":{"path":"` + stageDir + "/" + strconv.Itoa(i) + `"`
		responses = append(responses, response{Match: agentCall(open), Out: `{"return":7}`})

		for start := 0; start < len(file.Content); start += guestWriteSize {
			responses = append(responses, response{Match: agentCall(writeCall), Out: `{"return":{"count":1}}`})
		}

		responses = append(responses, response{Match: agentCall(writeClose), Out: `{"return":{}}`})

		status := execExitsZero
		if failInstall {
			status = execExits(1, "install: cannot create regular file")
		}
		responses = append(responses, execResponses(status)...)
	}

	for range len(wantReloads) + 1 {
		responses = append(responses, execResponses(execExitsZero)...)
	}

	return responses
}

func wantFilePass(files []writeFile) []string {
	want := []string{"guest-info", "exec /usr/bin/install -d -m 0700 " + stageDir}
	for i, file := range files {
		stage := stageDir + "/" + strconv.Itoa(i)
		owner, group, _ := strings.Cut(file.Owner, ":")
		want = append(want, "open "+stage)
		if len(file.Content) > 0 {
			want = append(want, "write")
		}
		want = append(
			want,
			"close",
			"exec /usr/bin/install -D -o "+owner+" -g "+group+" -m "+file.Permissions+" "+stage+" "+file.Path,
		)
	}

	want = append(want, wantReloads...)

	return append(want, "exec /usr/bin/rm -rf "+stageDir)
}

func summarize(t *testing.T, lines []string) []string {
	t.Helper()

	var summary []string
	for _, line := range lines {
		if line == stateCall {
			continue
		}

		var command struct {
			Execute   string `json:"execute"`
			Arguments struct {
				Path string   `json:"path"`
				Arg  []string `json:"arg"`
			} `json:"arguments"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, agentCall(""))), &command), line)

		switch command.Execute {
		case "guest-file-open":
			summary = append(summary, "open "+command.Arguments.Path)
		case "guest-file-write":
			if summary[len(summary)-1] != "write" {
				summary = append(summary, "write")
			}
		case "guest-file-close":
			summary = append(summary, "close")
		case "guest-exec":
			summary = append(summary, strings.Join(append([]string{"exec", command.Arguments.Path}, command.Arguments.Arg...), " "))
		case "guest-exec-status":
		default:
			summary = append(summary, command.Execute)
		}
	}

	return summary
}

func TestMachine_Update(t *testing.T) {
	tests := []struct {
		name          string
		state         string
		stamp         func(r Recipe) *Recipe
		cut           bool
		responses     func(files []writeFile) []response
		wantPass      bool
		wantCalls     []string
		wantOut       []string
		wantNotOut    string
		wantStamp     bool
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:      "happy path - up to date",
			state:     StateRunning,
			stamp:     func(r Recipe) *Recipe { return &r },
			wantOut:   []string{"the vm is up to date\n"},
			wantStamp: true,
		},
		{
			name:      "happy path - no vm",
			state:     stateUndef,
			stamp:     func(r Recipe) *Recipe { return &r },
			wantOut:   []string{"no vm to update\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - file changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, false) },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - agent changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["vm/agent/xena-agent"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, false) },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - keys changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["keys"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, false) },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "error - rebuild part changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["disk"] = "old"
				r.Parts["keys"] = "old"
				return &r
			},
			wantOut:    []string{"the vm needs a rebuild for: disk\n" + rebuildSteps},
			wantNotOut: "keys",
			wantErr:    ErrRebuildNeeded,
		},
		{
			name:  "error - claude changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				return &r
			},
			wantOut: []string{"the vm needs a rebuild for: claude (no in-place update yet)\n" + rebuildSteps},
			wantErr: ErrRebuildNeeded,
		},
		{
			name:    "error - no stamp",
			state:   StateRunning,
			stamp:   func(Recipe) *Recipe { return nil },
			wantOut: []string{"built before recipe stamps", rebuildSteps},
			wantErr: ErrRebuildNeeded,
		},
		{
			name:  "error - vm off",
			state: stateShutOff,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			wantErr:       ErrNotRunning,
			wantErrPrefix: "updating vm: vm is not running: shut off; run xena vm start, then make vm-update",
		},
		{
			name:          "error - network cut",
			state:         StateRunning,
			stamp:         func(r Recipe) *Recipe { return &r },
			cut:           true,
			wantErr:       ErrCut,
			wantErrPrefix: "updating vm: ",
			wantStamp:     true,
		},
		{
			name:  "error - guest-exec disabled",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return []response{{Match: agentCall(infoCall), Out: guestInfo("guest-exec", "")}}
			},
			wantCalls:     []string{"guest-info"},
			wantErr:       errGuestCommandDisabled,
			wantErrPrefix: "updating vm: checking guest agent: ",
		},
		{
			name:  "error - install fails in vm",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, true) },
			wantErr:   errGuestExecFailed,
			wantErrPrefix: "updating vm: running /usr/bin/install in vm: command failed in vm: exit 1: " +
				"install: cannot create regular file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			m, files := newUpdateFixture(t)

			responses := []response{{Match: stateCall, Out: tt.state + "\n"}}
			if tt.responses != nil {
				responses = append(responses, tt.responses(files)...)
			}
			fake := newFakeExec(t, responses)
			m.virt = fakeHypervisor{exec: fake}

			current, err := m.Recipe()
			require.NoError(t, err)

			stamp := tt.stamp(Recipe{Version: current.Version, Parts: maps.Clone(current.Parts)})
			if stamp != nil {
				require.NoError(t, WriteRecipe(RecipePath(), *stamp))
			}

			if tt.cut {
				require.NoError(t, os.WriteFile(config.CutMarker(), nil, 0o600))
			}

			var out bytes.Buffer

			// when
			err = m.Update(context.Background(), &out)

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)

			for _, want := range tt.wantOut {
				require.Contains(t, out.String(), want)
			}

			if tt.wantNotOut != "" {
				require.NotContains(t, out.String(), tt.wantNotOut)
			}

			calls := summarize(t, fake.lines())
			switch {
			case tt.wantPass:
				require.Equal(t, wantFilePass(files), calls)
			case tt.wantCalls != nil:
				require.Equal(t, tt.wantCalls, calls)
			case !errors.Is(tt.wantErr, errGuestExecFailed):
				require.Empty(t, calls)
			}

			if stamp == nil {
				require.NoFileExists(t, RecipePath())
				return
			}

			got, err := ReadRecipe(RecipePath())
			require.NoError(t, err)
			if tt.wantStamp {
				require.Equal(t, current, got)
			} else {
				require.NotEqual(t, current, got)
			}
		})
	}
}
