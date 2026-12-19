package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgent_writeMapleConfig(t *testing.T) {
	tests := []struct {
		name     string
		stdin    string
		existing string
		looseDir bool
		want     string
		wantErr  error
	}{
		{name: "happy path - writes the config", stdin: `{"a":1}`, want: `{"a":1}`},
		{name: "happy path - replaces existing config", stdin: `{"a":2}`, existing: `{"a":1}`, want: `{"a":2}`},
		{name: "happy path - tightens a loose folder", stdin: `{"a":1}`, looseDir: true, want: `{"a":1}`},
		{name: "error - empty value keeps existing", existing: `{"a":1}`, want: `{"a":1}`, wantErr: ErrEmptyValue},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, tt.stdin)
			dir := filepath.Join(h.agent.home, ".config", "maple")
			path := filepath.Join(dir, "config.json")

			if tt.existing != "" {
				writeFile(t, path, tt.existing)
			}

			if tt.looseDir {
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.Chmod(dir, 0o755))
			}

			// when
			err := h.agent.writeMapleConfig()

			// then
			require.ErrorIs(t, err, tt.wantErr)

			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tt.want, string(got))

			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

			dirInfo, err := os.Stat(dir)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

			leftover, err := filepath.Glob(filepath.Join(dir, ".config.json.*"))
			require.NoError(t, err)
			require.Empty(t, leftover)
		})
	}
}
