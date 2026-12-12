package expose_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hookPath = "../../deploy/libvirt/hooks/qemu"

func TestQemuHook(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		fakeExit int
		want     string
		wantLog  string
	}{
		{
			name: "happy path - release closes exposures",
			args: []string{"xena-dev", "release", "end"},
			want: "firewall unexpose-all\n",
		},
		{name: "happy path - stopped does nothing", args: []string{"xena-dev", "stopped", "end"}},
		{name: "happy path - started does nothing", args: []string{"xena-dev", "started", "begin"}},
		{name: "happy path - other domain does nothing", args: []string{"other-vm", "release", "end"}},
		{
			name:     "happy path - failed close still exits 0 and logs",
			args:     []string{"xena-dev", "release", "end"},
			fakeExit: 1,
			want:     "firewall unexpose-all\n",
			wantLog:  "-t xena closing exposed ports on VM stop failed\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			calls := filepath.Join(dir, "calls")
			fake := filepath.Join(dir, "xena")
			script := "#!/usr/bin/env bash\necho \"$*\" >> " + calls + "\nexit " + strconv.Itoa(tt.fakeExit) + "\n"
			require.NoError(t, os.WriteFile(fake, []byte(script), 0o755))

			logs := filepath.Join(dir, "logs")
			logger := "#!/usr/bin/env bash\necho \"$*\" >> " + logs + "\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "logger"), []byte(logger), 0o755))

			// #nosec G204 -- the test runs the repo's own hook with fixed arguments from the table.
			cmd := exec.CommandContext(t.Context(), "bash", append(append([]string{hookPath}, tt.args...), "-")...)
			cmd.Env = append(os.Environ(), "XENA_BIN="+fake, "PATH="+dir+":"+os.Getenv("PATH"))
			cmd.Stdin = strings.NewReader("<domain/>")

			// when
			out, err := cmd.CombinedOutput()

			// then
			require.NoError(t, err, string(out))

			gotLog, logErr := os.ReadFile(logs)
			if tt.wantLog == "" {
				require.ErrorIs(t, logErr, os.ErrNotExist)
			} else {
				require.NoError(t, logErr)
				assert.Equal(t, tt.wantLog, string(gotLog))
			}

			got, readErr := os.ReadFile(calls)
			if tt.want == "" {
				require.ErrorIs(t, readErr, os.ErrNotExist)
				return
			}

			require.NoError(t, readErr)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestExposeUnits(t *testing.T) {
	shared := []string{
		"Type=oneshot",
		"StateDirectory=xena-expose",
		"StateDirectoryMode=0755",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ProtectHome=yes",
		"PrivateTmp=yes",
		"CapabilityBoundingSet=CAP_NET_ADMIN",
	}
	tests := []struct {
		name string
		path string
		exec string
	}{
		{
			name: "happy path - expose unit",
			path: "../../deploy/systemd/xena-expose@.service",
			exec: "ExecStart=/usr/local/bin/xena firewall expose %i",
		},
		{
			name: "happy path - unexpose unit",
			path: "../../deploy/systemd/xena-unexpose@.service",
			exec: "ExecStart=/usr/local/bin/xena firewall unexpose %i",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			data, err := os.ReadFile(tt.path)
			require.NoError(t, err)

			// when
			lines := strings.Split(string(data), "\n")

			// then
			for _, want := range append(shared, tt.exec) {
				assert.Contains(t, lines, want)
			}

			assert.NotContains(t, string(data), "[Install]")
		})
	}
}
