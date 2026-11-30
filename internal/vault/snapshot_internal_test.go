package vault

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestActiveSession(t *testing.T) {
	tests := []struct {
		name      string
		file      string
		writeFile bool
		folder    bool
		want      string
		wantErr   error
	}{
		{
			name:      "happy path - uuid",
			file:      "11111111-2222-3333-4444-555555555555\n",
			writeFile: true,
			want:      "11111111-2222-3333-4444-555555555555",
		},
		{name: "happy path - trailing spaces", file: "  abc_ID-1  \n", writeFile: true, want: "abc_ID-1"},
		{name: "happy path - longest id", file: strings.Repeat("a", 64), writeFile: true, want: strings.Repeat("a", 64)},
		{name: "error - no file", wantErr: errNoSession},
		{name: "error - empty file", file: "\n", writeFile: true, wantErr: errNoSession},
		{name: "error - slash", file: "a/b", writeFile: true, wantErr: errSessionID},
		{name: "error - dot dot", file: "..", writeFile: true, wantErr: errSessionID},
		{name: "error - too long", file: strings.Repeat("a", 65), writeFile: true, wantErr: errSessionID},
		{name: "error - not utf8", file: "\xff", writeFile: true, wantErr: errSessionID},
		{name: "error - inner space", file: "a b", writeFile: true, wantErr: errSessionID},
		{name: "error - session is a folder", folder: true, wantErr: syscall.EISDIR},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			if tt.writeFile {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "session"), []byte(tt.file), 0o600))
			}

			if tt.folder {
				require.NoError(t, os.Mkdir(filepath.Join(dir, "session"), 0o700))
			}

			// when
			got, err := activeSession(dir)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestServer_snapshot(t *testing.T) {
	const session = "11111111-2222-3333-4444-555555555555"

	text := func(s string) *string { return &s }
	big := strings.Repeat("x", maxSnapshotBytes+1)

	tests := []struct {
		name      string
		rel       string
		session   string
		content   string
		writeNote bool
		noteDir   bool
		blockDir  bool
		existing  *string
		want      *string
		wantErr   error
	}{
		{
			name:      "happy path - existing note",
			rel:       "Projects/A.md",
			session:   session,
			content:   "---\ntitle: a\n---\nbody\n",
			writeNote: true,
			want:      text("---\ntitle: a\n---\nbody\n"),
		},
		{name: "happy path - missing note", rel: "Projects/B.md", session: session, want: text("")},
		{
			name:      "happy path - nested path",
			rel:       "Projects/Xena/Plan.md",
			session:   session,
			content:   "plan",
			writeNote: true,
			want:      text("plan"),
		},
		{
			name:      "happy path - second write keeps the first copy",
			rel:       "Projects/A.md",
			session:   session,
			content:   "new",
			writeNote: true,
			existing:  text("old"),
			want:      text("old"),
		},
		{
			name:      "happy path - note at the cap",
			rel:       "Projects/A.md",
			session:   session,
			content:   big[1:],
			writeNote: true,
			want:      text(big[1:]),
		},
		{name: "happy path - note over the cap", rel: "Projects/A.md", session: session, content: big, writeNote: true},
		{name: "error - note is a folder", rel: "Projects/A.md", session: session, noteDir: true, wantErr: syscall.EISDIR},
		{
			name:      "error - snapshot folder blocked",
			rel:       "Projects/A.md",
			session:   session,
			content:   "a",
			writeNote: true,
			blockDir:  true,
			wantErr:   syscall.ENOTDIR,
		},
		{name: "error - no session file", rel: "Projects/A.md", content: "a", writeNote: true, wantErr: errNoSession},
		{
			name:      "error - session id with a slash",
			rel:       "Projects/A.md",
			session:   "../evil",
			content:   "a",
			writeNote: true,
			wantErr:   errSessionID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			root := t.TempDir()
			snaps := t.TempDir()
			server := &Server{Policy: NewPolicy(root), Snapshots: snaps, Logger: slog.New(slog.DiscardHandler)}

			if tt.session != "" {
				require.NoError(t, os.WriteFile(filepath.Join(snaps, "session"), []byte(tt.session+"\n"), 0o600))
			}

			if tt.writeNote {
				note := filepath.Join(root, filepath.FromSlash(tt.rel))
				require.NoError(t, os.MkdirAll(filepath.Dir(note), 0o700))
				require.NoError(t, os.WriteFile(note, []byte(tt.content), 0o600))
			}

			if tt.noteDir {
				require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(tt.rel)), 0o700))
			}

			blocker := filepath.Join(snaps, session, "Projects")
			if tt.blockDir {
				require.NoError(t, os.MkdirAll(filepath.Dir(blocker), 0o700))
				require.NoError(t, os.WriteFile(blocker, nil, 0o600))
			}

			dst := filepath.Join(snaps, session, filepath.FromSlash(tt.rel))
			if tt.existing != nil {
				require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o700))
				require.NoError(t, os.WriteFile(dst, []byte(*tt.existing), 0o600))
			}

			// when
			err := server.snapshot(tt.rel)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.NoFileExists(t, dst)
				if !tt.blockDir {
					require.Empty(t, snapshotFiles(t, snaps))
				}

				require.NoDirExists(t, filepath.Join(filepath.Dir(snaps), "evil"))
				return
			}

			require.NoError(t, err)
			if tt.want == nil {
				require.NoFileExists(t, dst)
				return
			}

			got, err := os.ReadFile(dst)
			require.NoError(t, err)
			require.Equal(t, *tt.want, string(got))

			info, err := os.Stat(dst)
			require.NoError(t, err)
			require.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
		})
	}
}

func snapshotFiles(t *testing.T, root string) []string {
	t.Helper()

	var files []string
	err := filepath.Walk(root, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if !info.IsDir() && info.Name() != "session" {
			files = append(files, path)
		}
		return nil
	})
	require.NoError(t, err)
	return files
}
