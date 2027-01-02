package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunKill(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "error - extra argument", args: []string{"--verify", "extra"}},
		{name: "error - unknown flag", args: []string{"--bogus"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			args := tc.args

			// when
			err := runKill(context.Background(), args, io.Discard)

			// then
			require.ErrorIs(t, err, errKillUsage)
		})
	}
}

func TestKillVMName(t *testing.T) {
	repoVM, err := os.ReadFile(filepath.Join("..", "..", "config", "vm.yaml"))
	require.NoError(t, err)

	tests := []struct {
		name    string
		vmYAML  string
		want    string
		wantOut string
	}{
		{
			name:   "happy path - name from vm settings",
			vmYAML: strings.Replace(string(repoVM), "name: xena-dev\n", "name: xena-scratch\n", 1),
			want:   "xena-scratch",
		},
		{
			name:    "error - missing vm settings falls back and says so",
			want:    "xena-dev",
			wantOut: "vm settings: FAILED: ",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			t.Setenv("XENA_REPO_CONFIG_DIR", dir)
			if tc.vmYAML != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "vm.yaml"), []byte(tc.vmYAML), 0o600))
			}
			var out bytes.Buffer

			// when
			got := killVMName(&out)

			// then
			assert.Equal(t, tc.want, got)
			if tc.wantOut == "" {
				assert.Empty(t, out.String())
			} else {
				assert.Contains(t, out.String(), tc.wantOut)
				assert.Contains(t, out.String(), "pausing xena-dev")
			}
		})
	}
}
