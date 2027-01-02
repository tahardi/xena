package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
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
	tests := []struct {
		name     string
		nameLine string
		want     string
		wantOut  string
	}{
		{
			name:     "happy path - name from vm settings",
			nameLine: "name: xena-scratch\n",
			want:     "xena-scratch",
		},
		{
			name:     "error - empty name falls back and says so",
			nameLine: "name: \"\"\n",
			want:     "xena-dev",
			wantOut:  "vm settings: FAILED: no vm name",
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

			if tc.nameLine != "" {
				vmYAML := "version: 1\n" + tc.nameLine
				require.NoError(t, os.WriteFile(filepath.Join(dir, "vm.yaml"), []byte(vmYAML), 0o600))
			}

			var out bytes.Buffer

			// when
			got := killVMName(&out)

			// then
			assert.Equal(t, tc.want, got)

			if tc.wantOut == "" {
				assert.Empty(t, out.String())
				return
			}

			assert.Contains(t, out.String(), tc.wantOut)
			assert.Contains(t, out.String(), "pausing xena-dev")
		})
	}
}
