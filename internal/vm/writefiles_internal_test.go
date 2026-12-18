package vm

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena"
)

func renderTestSeed(t *testing.T) Seed {
	t.Helper()

	keys := testKeys(t)
	automation := "ssh-ed25519 " + ed25519Blob(t, "ssh-ed25519", nil) + " xena-automation"
	data := NewSeedData(testConfig(), keys[0], keys[1], keys[2], automation, time.Unix(1792800000, 0))

	seed, err := RenderSeed(data)
	require.NoError(t, err)

	return seed
}

func TestParseWriteFiles(t *testing.T) {
	appendEntry := "write_files:\n  - path: /etc/x\n    encoding: b64\n    content: eA==\n    append: true\n"
	badBase64 := "write_files:\n  - path: /etc/x\n    encoding: b64\n    content: '!!!'\n"

	tests := []struct {
		name          string
		userData      []byte
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:          "error - append entry",
			userData:      []byte(appendEntry),
			wantErr:       errAppendFile,
			wantErrPrefix: "parsing write_files: ",
		},
		{
			name:          "error - bad base64",
			userData:      []byte(badBase64),
			wantErrPrefix: "decoding /etc/x: ",
		},
		{
			name:          "error - bad yaml",
			userData:      []byte("write_files: [\n"),
			wantErrPrefix: "parsing write_files: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			userData := tt.userData

			// when
			files, err := parseWriteFiles(userData)

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			require.Nil(t, files)
		})
	}

	t.Run("happy path - rendered seed", func(t *testing.T) {
		// given
		seed := renderTestSeed(t)

		agent, err := xena.VMFiles.ReadFile("vm/agent/xena-agent")
		require.NoError(t, err)

		// when
		files, err := parseWriteFiles(seed.UserData)

		// then
		require.NoError(t, err)

		byPath := map[string]writeFile{}
		for _, file := range files {
			byPath[file.Path] = file
		}

		require.Equal(
			t,
			writeFile{Path: "/usr/local/lib/xena/xena-agent", Owner: "root:root", Permissions: "0755", Content: agent},
			byPath["/usr/local/lib/xena/xena-agent"],
		)
		require.Equal(t, "dev:dev", byPath["/home/dev/.config/pnpm/rc"].Owner)

		first, _, _ := strings.Cut(string(byPath["/etc/environment"].Content), "\n")
		require.True(t, strings.HasPrefix(first, "PATH="), first)
	})
}
