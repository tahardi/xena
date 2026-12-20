package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/config"
)

const scratchName = "xena-scratch"

func forScratch(responses []response) []response {
	out := make([]response, len(responses))
	for i, r := range responses {
		r.Match = strings.ReplaceAll(r.Match, "xena-dev", scratchName)
		out[i] = r
	}

	return out
}

func linesForScratch(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.ReplaceAll(line, "xena-dev", scratchName)
	}

	return out
}

func newScratchMachine(t *testing.T, fake *fakeExec) *Machine {
	t.Helper()

	m := newTestMachine(t, fake, nil, nil)
	m.config.Name = scratchName
	m.config.DiskGiB = 40
	m.config.Network.VMAddress = "192.168.150.11"
	m.config.Network.MAC = "52:54:00:78:65:6f"

	keys := writeKeyFiles(t)
	m.interactiveKey, m.backupKey, m.carryKey = keys[0], keys[1], keys[2]

	image := []byte("fake image bytes")
	sum := sha256.Sum256(image)
	m.config.Image = config.VMImage{URL: "http://192.0.2.1/never", SHA256: hex.EncodeToString(sum[:])}
	images := filepath.Join(m.dir, "images")
	require.NoError(t, os.MkdirAll(images, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(images, m.config.Image.SHA256[:12]+".img"), image, 0o600))

	return m
}

func TestMachine_BuildScratch(t *testing.T) {
	tests := []struct {
		name          string
		state         string
		cloudInitFail bool
		noDir         bool
		cut           bool
		stateErr      bool
		lsRemoteErr   error
		wantErr       error
		wantErrPrefix string
	}{
		{name: "happy path - builds an unencrypted scratch vm", state: "undefined"},
		{name: "happy path - replaces an existing scratch vm", state: "running"},
		{
			name:          "error - cloud-init fails but pins the host key",
			state:         "undefined",
			cloudInitFail: true,
			wantErr:       ErrCloudInit,
		},
		{name: "error - vm dir missing", noDir: true, wantErrPrefix: "checking vm dir: "},
		{name: "error - network cut", state: "undefined", cut: true, wantErr: ErrCut},
		{name: "error - replacing scratch vm", stateErr: true, wantErrPrefix: "replacing scratch vm: "},
		{
			name:          "error - dotclaude main unreadable",
			state:         "running",
			lsRemoteErr:   errLsRemote,
			wantErr:       errLsRemote,
			wantErrPrefix: "building scratch vm: resolving dotclaude main: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			configDir := t.TempDir()
			stateDir := t.TempDir()
			t.Setenv("XENA_CONFIG_DIR", configDir)
			t.Setenv("XENA_STATE_DIR", stateDir)

			automation := filepath.Join(configDir, "automation_ed25519")
			require.NoError(t, os.WriteFile(automation, []byte("old"), 0o600))
			require.NoError(t, os.WriteFile(RecipePath(), []byte("{}"), 0o600))

			var throwaway, definedXML string
			var m *Machine

			head := []response{{Match: stateCall, Out: tt.state + "\n"}}
			if tt.stateErr {
				head = []response{{Match: stateCall, Err: errFake}}
			}
			if tt.state == "running" {
				head = append(head, response{Match: lv + "destroy xena-dev"}, response{Match: lv + "undefine xena-dev"})
			}

			ready := readyResponses(resultDone)
			if tt.cloudInitFail {
				ready = slices.Concat(readyResponses(resultFailed), []response{
					{Match: agentCall(outputOpen), Out: `{"return":1003}`},
					{Match: agentCall(outputSeek), Out: `{"return":{"position":0,"eof":false}}`},
					{Match: agentCall(outputRead), Out: agentRead("ok\nfirstboot failed\n")},
					{Match: agentCall(outputClose), Out: `{"return":{}}`},
				})
			}

			hostKey := ed25519Blob(t, "ssh-ed25519", nil)
			tail := hostKeyResponses("ssh-ed25519 " + hostKey + " root@xena-scratch\n")
			if !tt.cloudInitFail {
				tail = append(tail, response{Match: lv + "update-device xena-dev"})
			}

			responses := forScratch(slices.Concat(
				[]response{lsRemoteResponse(dotclaudeMain, tt.lsRemoteErr)},
				head,
				[]response{
					{Match: "ssh-keygen", Effect: func(args []string) {
						throwaway = args[len(args)-1]
						pub := "ssh-ed25519 " + ed25519Blob(t, "ssh-ed25519", nil) + " xena-automation\n"
						require.NoError(t, os.WriteFile(throwaway, []byte("private"), 0o600))
						require.NoError(t, os.WriteFile(throwaway+".pub", []byte(pub), 0o600))
					}},
					{Match: "cloud-localds", Effect: func(args []string) {
						require.NoError(t, os.WriteFile(args[1], []byte("iso"), 0o600))
					}},
					{Match: "qemu-img convert -f qcow2 -O qcow2 /", Effect: func(args []string) {
						require.NoFileExists(t, m.DiskPath())
						createEmpty(t)(args)
					}},
					{Match: "qemu-img resize -f qcow2"},
					{Match: lv + "define"},
					{Match: lv + "start xena-dev"},
				},
				ready,
				tail,
			))

			fake := newFakeExec(t, responses)
			m = newScratchMachine(t, fake)

			now := time.Date(2026, time.December, 18, 12, 0, 0, 0, time.UTC)
			prepared := preparedPath(t, m, now)
			require.NoError(t, os.WriteFile(prepared, []byte("prepared"), 0o600))

			if tt.state == "running" {
				require.NoError(t, os.WriteFile(m.DiskPath(), []byte("old disk"), 0o600))
			}

			if tt.noDir {
				m.dir = filepath.Join(t.TempDir(), "missing")
			}

			if tt.cut {
				cut := filepath.Join(t.TempDir(), "cut")
				t.Setenv("XENA_CUT_MARKER", cut)
				require.NoError(t, os.WriteFile(cut, nil, 0o600))
			}

			// when
			err := m.BuildScratch(context.Background(), &http.Client{}, now)

			// then
			old, readErr := os.ReadFile(automation)
			require.NoError(t, readErr)
			require.Equal(t, "old", string(old))
			require.NoFileExists(t, filepath.Join(stateDir, "vm-built-at"))
			require.NoFileExists(t, filepath.Join(stateDir, "vm-fresh"))
			require.FileExists(t, RecipePath())

			if tt.noDir {
				requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
				require.Empty(t, fake.lines())
				return
			}

			if tt.lsRemoteErr != nil {
				requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
				require.Equal(t, []string{lsRemoteCall}, fake.lines())
				require.FileExists(t, m.DiskPath())
				return
			}

			if tt.stateErr {
				requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
				require.Equal(t, linesForScratch([]string{lsRemoteCall, stateCall}), fake.lines())
				return
			}

			if tt.cut {
				requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
				require.Equal(t, lv+"define", fake.lines()[len(fake.lines())-1])
				return
			}

			disk := m.DiskPath()
			wantHead := []string{lsRemoteCall, stateCall}
			if tt.state == "running" {
				wantHead = append(wantHead, lv+"destroy xena-dev", lv+"undefine xena-dev")
			}

			wantCalls := linesForScratch(slices.Concat(
				wantHead,
				[]string{
					"ssh-keygen -q -t ed25519 -N  -C xena-automation -f " + throwaway,
				},
			))
			require.Equal(t, wantCalls, fake.lines()[:len(wantCalls)])
			require.Contains(t, fake.lines(), "qemu-img convert -f qcow2 -O qcow2 "+prepared+" "+disk)
			require.Contains(t, fake.lines(), "qemu-img resize -f qcow2 "+disk+" 40G")
			require.Contains(t, fake.lines(), lv+"start "+scratchName)
			for _, line := range fake.lines() {
				require.NotContains(t, line, "--object")
				require.NotContains(t, line, "secret-define")
			}

			definedXML = strings.Join(fake.stdinOf(lv+"define"), "")
			require.Contains(t, definedXML, "<name>"+scratchName+"</name>")
			require.NotContains(t, definedXML, "<encryption")

			require.NoDirExists(t, filepath.Dir(throwaway))

			known, knownErr := os.ReadFile(m.knownHosts)
			require.NoError(t, knownErr)
			require.Equal(t, "192.168.150.11 ssh-ed25519 "+hostKey+"\n", string(known))

			if tt.cloudInitFail {
				requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
				require.FileExists(t, m.SeedPath())
				return
			}

			require.NoError(t, err)
			require.NoFileExists(t, m.SeedPath())
		})
	}
}

func TestMachine_DestroyScratch(t *testing.T) {
	t.Run("happy path - keeps the work vm recipe stamps", func(t *testing.T) {
		// given
		t.Setenv("XENA_STATE_DIR", t.TempDir())

		fake := newFakeExec(t, forScratch([]response{
			{Match: stateCall, Out: "shut off\n"},
			{Match: lv + "undefine xena-dev"},
		}))
		m := newScratchMachine(t, fake)

		require.NoError(t, os.WriteFile(RecipePath(), []byte("{}"), 0o600))
		require.NoError(t, os.MkdirAll(snapshotRecipesDir(), 0o700))
		require.NoError(t, os.WriteFile(snapshotRecipePath("before"), []byte("{}"), 0o600))
		require.NoError(t, os.WriteFile(m.DiskPath(), []byte("disk"), 0o600))
		require.NoError(t, os.WriteFile(m.knownHosts, []byte("known"), 0o600))

		// when
		err := m.DestroyScratch(context.Background())

		// then
		require.NoError(t, err)
		require.Equal(t, linesForScratch([]string{stateCall, lv + "undefine xena-dev"}), fake.lines())
		require.NoFileExists(t, m.DiskPath())
		require.NoFileExists(t, m.knownHosts)
		require.FileExists(t, RecipePath())
		require.FileExists(t, snapshotRecipePath("before"))
	})
}
