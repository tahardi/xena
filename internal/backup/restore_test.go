package backup_test

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/backup"
)

func TestRestore(t *testing.T) {
	tests := []struct {
		name        string
		files       []tarFile
		header      func(*tar.Header)
		nonEmpty    bool
		wantErr     error
		wantContain string
	}{
		{name: "happy path - reproduces every file"},
		{
			name:        "error - parent entry",
			files:       []tarFile{{name: "../evil", body: "x"}},
			wantErr:     backup.ErrUnsafeEntry,
			wantContain: "../evil",
		},
		{
			name:        "error - absolute entry",
			files:       []tarFile{{name: "/etc/evil", body: "x"}},
			wantErr:     backup.ErrUnsafeEntry,
			wantContain: "/etc/evil",
		},
		{
			name:  "error - symlink entry",
			files: []tarFile{{name: "config/link"}},
			header: func(h *tar.Header) {
				h.Typeflag = tar.TypeSymlink
				h.Linkname = "/etc/passwd"
			},
			wantErr:     backup.ErrUnsafeEntry,
			wantContain: "config/link",
		},
		{name: "error - target not empty", nonEmpty: true, wantErr: backup.ErrTargetNotEmpty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			keys := newKeys(t)
			b := newBackup(t, keys)

			archive, err := b.Run(t.Context())
			require.NoError(t, err)

			if tt.files != nil {
				archive = encryptFiles(t, keys, tt.files, tt.header)
			}

			target := t.TempDir()
			if tt.nonEmpty {
				writeFile(t, filepath.Join(target, "existing"), "x")
			}

			// when
			err = backup.Restore(t.Context(), "age", keys.identity, archive, target)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, tt.wantContain)
				return
			}

			require.NoError(t, err)

			for _, src := range b.Sources {
				entries, err := os.ReadDir(src.Dir)
				if os.IsNotExist(err) {
					assert.NoDirExists(t, filepath.Join(target, src.Name))
					continue
				}

				require.NoError(t, err)

				for _, e := range entries {
					if !e.Type().IsRegular() {
						assert.NoFileExists(t, filepath.Join(target, src.Name, e.Name()))
						continue
					}

					want, err := os.ReadFile(filepath.Join(src.Dir, e.Name()))
					require.NoError(t, err)

					got, err := os.ReadFile(filepath.Join(target, src.Name, e.Name()))
					require.NoError(t, err)
					assert.Equal(t, want, got)
				}
			}
		})
	}
}

func TestVerify(t *testing.T) {
	inventory := "repos: []\n"

	tests := []struct {
		name        string
		files       []tarFile
		wantErr     error
		wantContain string
	}{
		{name: "happy path - good archive"},
		{
			name: "error - hash mismatch",
			files: []tarFile{
				{name: "config/inventory.yaml", body: inventory},
				{name: "MANIFEST.sha256", body: sum("other") + "  config/inventory.yaml\n"},
			},
			wantErr:     backup.ErrHashMismatch,
			wantContain: "config/inventory.yaml",
		},
		{
			name: "error - missing file",
			files: []tarFile{
				{name: "config/inventory.yaml", body: inventory},
				{
					name: "MANIFEST.sha256",
					body: sum(inventory) + "  config/inventory.yaml\n" + sum("x") + "  config/missing.yaml\n",
				},
			},
			wantErr:     backup.ErrMissingFile,
			wantContain: "config/missing.yaml",
		},
		{
			name: "error - file not in manifest",
			files: []tarFile{
				{name: "config/inventory.yaml", body: inventory},
				{name: "config/extra.yaml", body: "x"},
				{name: "MANIFEST.sha256", body: sum(inventory) + "  config/inventory.yaml\n"},
			},
			wantErr:     backup.ErrUnlisted,
			wantContain: "config/extra.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			keys := newKeys(t)
			b := newBackup(t, keys)

			archive, err := b.Run(t.Context())
			require.NoError(t, err)

			if tt.files != nil {
				archive = encryptFiles(t, keys, tt.files, nil)
			}

			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)

			// when
			err = backup.Verify(t.Context(), "age", keys.identity, archive)

			// then
			entries, readErr := os.ReadDir(tmp)
			require.NoError(t, readErr)
			assert.Empty(t, entries)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, tt.wantContain)
				return
			}

			require.NoError(t, err)
		})
	}
}

func sum(body string) string {
	h := sha256.Sum256([]byte(body))
	return hex.EncodeToString(h[:])
}
