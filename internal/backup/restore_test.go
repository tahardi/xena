package backup_test

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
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
		wrongKey    bool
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
		{name: "error - wrong identity", wrongKey: true, wantContain: "restoring backup"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			keys := newKeys(t)
			b := newBackup(t, keys)
			writeFile(t, filepath.Join(b.Sources[2].Dir, "memory", "current", "MEMORY.md"), "made-up memory\n")

			archive, err := b.Run(t.Context())
			require.NoError(t, err)

			if tt.files != nil {
				archive = encryptFiles(t, keys, tt.files, tt.header)
			}

			identity := keys.identity
			if tt.wrongKey {
				identity = newKeys(t).identity
			}

			target := t.TempDir()
			if tt.nonEmpty {
				writeFile(t, filepath.Join(target, "existing"), "x")
			}

			// when
			err = backup.Restore(t.Context(), "age", identity, archive, target)

			// then
			if tt.wantErr != nil || tt.wantContain != "" {
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				require.ErrorContains(t, err, tt.wantContain)
				return
			}

			require.NoError(t, err)

			for _, src := range b.Sources {
				if _, err := os.Stat(src.Dir); os.IsNotExist(err) {
					assert.NoDirExists(t, filepath.Join(target, src.Name))
					continue
				}

				require.NoError(t, filepath.WalkDir(src.Dir, func(p string, d fs.DirEntry, err error) error {
					require.NoError(t, err)

					rel, err := filepath.Rel(src.Dir, p)
					require.NoError(t, err)

					restored := filepath.Join(target, src.Name, rel)
					switch {
					case d.IsDir():
						assert.DirExists(t, restored)
					case !d.Type().IsRegular():
						assert.NoFileExists(t, restored)
					default:
						// #nosec G122 G304 -- p is a file under the temp source folder this test made.
						want, err := os.ReadFile(p)
						require.NoError(t, err)

						got, err := os.ReadFile(restored)
						require.NoError(t, err)
						assert.Equal(t, want, got)
					}

					return nil
				}))
			}
		})
	}
}

func TestVerify(t *testing.T) {
	inventory := "repos: []\n"

	tests := []struct {
		name        string
		files       []tarFile
		extraName   string
		wantErr     error
		wantContain string
	}{
		{name: "happy path - good archive"},
		{name: "happy path - name with newline and escape", extraName: "note\n\x1b]0;x\a.md"},
		{
			name: "error - hash mismatch",
			files: []tarFile{
				{name: "config/inventory.yaml", body: inventory},
				{name: "MANIFEST.sha256", body: sum("other") + "  \"config/inventory.yaml\"\n"},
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
					body: sum(inventory) + "  \"config/inventory.yaml\"\n" + sum("x") + "  \"config/missing.yaml\"\n",
				},
			},
			wantErr:     backup.ErrMissingFile,
			wantContain: "config/missing.yaml",
		},
		{
			name: "error - file not in manifest",
			files: []tarFile{
				{name: "config/inventory.yaml", body: inventory},
				{name: "config/extra\x1b[2J.yaml", body: "x"},
				{name: "MANIFEST.sha256", body: sum(inventory) + "  \"config/inventory.yaml\"\n"},
			},
			wantErr:     backup.ErrUnlisted,
			wantContain: `"config/extra\x1b[2J.yaml"`,
		},
		{
			name:        "error - no manifest",
			files:       []tarFile{{name: "config/inventory.yaml", body: inventory}},
			wantErr:     fs.ErrNotExist,
			wantContain: "checking manifest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			keys := newKeys(t)
			b := newBackup(t, keys)
			if tt.extraName != "" {
				writeFile(t, filepath.Join(b.Sources[2].Dir, tt.extraName), "x")
			}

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
