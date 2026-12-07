package memory_test

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/memory"
	"github.com/tahardi/xena/internal/vmexec"
)

const (
	syncSecret = "ghp_madeup1234567890"
	memoryPath = ".claude/projects/p/memory/MEMORY.md"
)

var errFakeRunner = errors.New("fake runner failure")

type runCall struct {
	verb  string
	args  []string
	stdin []byte
}

type fakeRunner struct {
	out   map[string][]byte
	err   map[string]error
	calls []runCall
}

func (r *fakeRunner) Run(_ context.Context, verb string, args []string, stdin io.Reader) ([]byte, error) {
	call := runCall{verb: verb, args: args}
	if stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}

		call.stdin = data
	}

	r.calls = append(r.calls, call)

	return r.out[verb], r.err[verb]
}

func fakeSyncGitleaks(t *testing.T, mode string) string {
	t.Helper()

	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	finding := `[{"RuleID": "github-pat", "File": "'"$file"'", "Secret": "` + syncSecret + `"}]`

	body := `count=` + count + `
mode=` + mode + `
calls=0
[ ! -f "$count" ] || calls=$(<"$count")
echo $((calls + 1)) > "$count"
file="$9/claude-mem/claude-mem.sql"
[ "$mode" != fail ] || exit 1
[ "$mode" != outside ] || file="$9/../outside.sql"
if [ ! -f "$9/claude-mem/claude-mem.sql" ]; then
  echo '[]' > "$6"
elif [ "$calls" -eq 0 ] || [ "$mode" = always ]; then
  echo '` + finding + `' > "$6"
else
  echo '[]' > "$6"
fi
`

	return writeScript(t, dir, "gitleaks", body)
}

func exportTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()

	return buildTar(t, entries).Bytes()
}

const (
	wholeDump = "PRAGMA foreign_keys=OFF;\nBEGIN TRANSACTION;\nCREATE TABLE notes(body TEXT);\n" +
		"INSERT INTO notes VALUES('token " + syncSecret + "');\nCOMMIT;\n"
	tornDump = "PRAGMA foreign_keys=OFF;\nBEGIN TRANSACTION;\nCREATE TABLE notes(body TEXT);\n" +
		"INSERT INTO notes VALUES('token " + syncSecret + "');\nROLLBACK; -- due to errors\n"
	tablelessDump = "PRAGMA foreign_keys=OFF;\nBEGIN TRANSACTION;\nCOMMIT;\n"
	headWindow    = 4096
)

var (
	redactedDump = strings.ReplaceAll(wholeDump, syncSecret, "[REDACTED:github-pat]")
	notesOnly    = []tarEntry{{name: memoryPath, body: "remember this"}}
	fullExport   = withDump(wholeDump)
	lateSchema   = "PRAGMA foreign_keys=OFF;\n-- " + strings.Repeat("x", headWindow) + "\n" +
		"CREATE TABLE notes(body TEXT);\nCOMMIT;\n"
)

func withDump(body string) []tarEntry {
	return append(slices.Clone(notesOnly), tarEntry{name: ".claude-mem/claude-mem.sql", body: body})
}

func seedCurrentDump(t *testing.T, dir string) {
	t.Helper()

	path := filepath.Join(dir, "current", "claude-mem", "claude-mem.sql")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(redactedDump), 0o600))
}

func bashOnlyPath(t *testing.T) string {
	t.Helper()

	bash, err := exec.LookPath("bash")
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, os.Symlink(bash, filepath.Join(dir, "bash")))

	return dir
}

func seedCurrent(t *testing.T, dir string) {
	t.Helper()

	path := filepath.Join(dir, "current", "projects", "old", "memory", "OLD.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
}

func requireModes(t *testing.T, dir string) {
	t.Helper()

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		require.NoError(t, err)

		if path == dir {
			return nil
		}

		info, err := d.Info()
		require.NoError(t, err)

		want := os.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}

		require.Equal(t, want, info.Mode().Perm(), path)

		return nil
	})
	require.NoError(t, err)
}

func requireNoStaging(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	for _, e := range entries {
		require.False(t, strings.HasPrefix(e.Name(), ".staging-"), e.Name())
		require.False(t, strings.HasPrefix(e.Name(), ".old-"), e.Name())
	}
}

func TestSync_Pull(t *testing.T) {
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name          string
		export        []tarEntry
		exportErr     error
		existing      bool
		force         bool
		existingDump  bool
		noSqlite      bool
		gitleaksMode  string
		want          memory.Result
		wantFiles     map[string]string
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:   "happy path - first pull",
			export: fullExport,
			want:   memory.Result{Time: now, Files: 2, Redactions: 1},
			wantFiles: map[string]string{
				"projects/p/memory/MEMORY.md": "remember this",
				"claude-mem/claude-mem.sql":   redactedDump,
			},
		},
		{
			name:     "happy path - replaces existing copy",
			export:   fullExport,
			existing: true,
			want:     memory.Result{Time: now, Files: 2, Redactions: 1},
			wantFiles: map[string]string{
				"projects/p/memory/MEMORY.md": "remember this",
				"claude-mem/claude-mem.sql":   redactedDump,
			},
		},
		{
			name:     "error - empty export",
			existing: true,
			wantErr:  memory.ErrEmptyExport,
		},
		{
			name:      "happy path - empty export forced",
			existing:  true,
			force:     true,
			want:      memory.Result{Time: now},
			wantFiles: map[string]string{},
		},
		{
			name:         "error - secrets remain",
			export:       fullExport,
			existing:     true,
			gitleaksMode: "always",
			wantErr:      memory.ErrSecretsRemain,
		},
		{
			name:          "error - torn claude-mem dump",
			export:        withDump(tornDump),
			existing:      true,
			wantErr:       memory.ErrTornDatabase,
			wantErrPrefix: "checking claude-mem dump: incomplete claude-mem dump",
		},
		{
			name:          "error - empty claude-mem dump",
			export:        withDump(""),
			existing:      true,
			wantErr:       memory.ErrTornDatabase,
			wantErrPrefix: "checking claude-mem dump: incomplete claude-mem dump",
		},
		{
			name:          "error - dump with no tables",
			export:        withDump(tablelessDump),
			existing:      true,
			wantErr:       memory.ErrTornDatabase,
			wantErrPrefix: "checking claude-mem dump: incomplete claude-mem dump",
		},
		{
			name:          "error - dump missing with a copy in place",
			export:        notesOnly,
			existing:      true,
			existingDump:  true,
			wantErr:       memory.ErrMissingDump,
			wantErrPrefix: "checking claude-mem dump: missing claude-mem dump",
		},
		{
			name:          "error - schema only past the head window",
			export:        withDump(lateSchema),
			existing:      true,
			wantErr:       memory.ErrTornDatabase,
			wantErrPrefix: "checking claude-mem dump: incomplete claude-mem dump",
		},
		{
			name:     "happy path - dump missing with notes but no dump in place",
			export:   notesOnly,
			existing: true,
			want:     memory.Result{Time: now, Files: 1},
			wantFiles: map[string]string{
				"projects/p/memory/MEMORY.md": "remember this",
			},
		},
		{
			name:      "happy path - dump missing with no copy yet",
			export:    notesOnly,
			want:      memory.Result{Time: now, Files: 1},
			wantFiles: map[string]string{"projects/p/memory/MEMORY.md": "remember this"},
		},
		{
			name:         "happy path - dump missing but forced",
			export:       notesOnly,
			existing:     true,
			existingDump: true,
			force:        true,
			want:         memory.Result{Time: now, Files: 1},
			wantFiles:    map[string]string{"projects/p/memory/MEMORY.md": "remember this"},
		},
		{
			name:     "happy path - no sqlite3 on the path",
			export:   fullExport,
			noSqlite: true,
			want:     memory.Result{Time: now, Files: 2, Redactions: 1},
			wantFiles: map[string]string{
				"projects/p/memory/MEMORY.md": "remember this",
				"claude-mem/claude-mem.sql":   redactedDump,
			},
		},
		{
			name:          "error - scan fails",
			export:        fullExport,
			existing:      true,
			gitleaksMode:  "fail",
			wantErrPrefix: "scanning memory",
		},
		{
			name:          "error - finding outside staging dir",
			export:        fullExport,
			existing:      true,
			gitleaksMode:  "outside",
			wantErrPrefix: "redacting memory",
		},
		{
			name:      "happy path - memory files only",
			export:    notesOnly,
			want:      memory.Result{Time: now, Files: 1},
			wantFiles: map[string]string{"projects/p/memory/MEMORY.md": "remember this"},
		},
		{
			name:      "happy path - empty export with no copy yet",
			want:      memory.Result{Time: now},
			wantFiles: map[string]string{},
		},
		{
			name:     "error - unsafe entry",
			export:   []tarEntry{{name: memoryPath, typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}},
			existing: true,
			wantErr:  memory.ErrUnsafeEntry,
		},
		{
			name:          "error - export fails",
			exportErr:     errFakeRunner,
			existing:      true,
			wantErrPrefix: "exporting memory",
		},
		{
			name:          "error - export over the reply cap",
			exportErr:     vmexec.ErrReplyTooLarge,
			existing:      true,
			wantErr:       vmexec.ErrReplyTooLarge,
			wantErrPrefix: "exporting memory: vm reply too large",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := filepath.Join(t.TempDir(), "memory")
			require.NoError(t, os.MkdirAll(dir, 0o700))

			if tt.existing {
				seedCurrent(t, dir)
			}

			if tt.existingDump {
				seedCurrentDump(t, dir)
			}

			runner := &fakeRunner{
				out: map[string][]byte{"memory-export": exportTar(t, tt.export...)},
				err: map[string]error{"memory-export": tt.exportErr},
			}
			sync := memory.NewSync(
				runner,
				dir,
				fakeSyncGitleaks(t, cmp.Or(tt.gitleaksMode, "once")),
				func() time.Time { return now },
				slog.New(slog.DiscardHandler),
			)

			if tt.noSqlite {
				t.Setenv("PATH", bashOnlyPath(t))
			}

			// when
			got, err := sync.Pull(context.Background(), tt.force)

			// then
			requireNoStaging(t, dir)

			if tt.wantErr != nil || tt.wantErrPrefix != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				require.NotContains(t, err.Error(), syncSecret)
				want := map[string]string{"projects/old/memory/OLD.md": "old"}
				if tt.existingDump {
					want["claude-mem/claude-mem.sql"] = redactedDump
				}

				require.Equal(t, want, readTree(t, filepath.Join(dir, "current")))
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.wantFiles, readTree(t, filepath.Join(dir, "current")))

			data, err := os.ReadFile(filepath.Join(dir, "last-sync.json"))
			require.NoError(t, err)

			var last memory.Result
			require.NoError(t, json.Unmarshal(data, &last))
			require.Equal(t, tt.want, last)

			requireModes(t, dir)
		})
	}
}

func TestSync_Restore(t *testing.T) {
	tests := []struct {
		name          string
		seed          []string
		emptyReviewed bool
		reviewed      bool
		importErr     error
		wantBody      string
		wantErr       error
		wantErrPrefix string
		wantHints     []string
	}{
		{
			name:     "happy path - latest copy when asked",
			wantBody: "current",
		},
		{
			name:     "happy path - reviewed copy by default",
			reviewed: true,
			wantBody: "reviewed",
		},
		{
			name:          "error - no reviewed copy",
			seed:          []string{"current"},
			reviewed:      true,
			wantErr:       memory.ErrNoMemoryCopy,
			wantErrPrefix: "restoring memory",
			wantHints:     []string{"xena memory reviewed", "--latest"},
		},
		{
			name:          "error - empty reviewed copy",
			seed:          []string{"current"},
			emptyReviewed: true,
			reviewed:      true,
			wantErr:       memory.ErrNoMemoryCopy,
			wantErrPrefix: "restoring memory",
			wantHints:     []string{"xena memory reviewed", "--latest"},
		},
		{
			name:          "error - no latest copy",
			seed:          []string{"reviewed"},
			wantErr:       memory.ErrNoMemoryCopy,
			wantErrPrefix: "restoring memory",
			wantHints:     []string{"xena memory sync"},
		},
		{
			name:          "error - import fails",
			importErr:     errFakeRunner,
			wantErrPrefix: "importing memory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			seed := tt.seed
			if seed == nil {
				seed = []string{"current", "reviewed"}
			}

			for _, tree := range seed {
				for name, body := range map[string]string{
					"projects/p/memory/MEMORY.md": tree,
					"claude-mem/claude-mem.sql":   tree,
				} {
					path := filepath.Join(dir, tree, name)
					require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
					require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
				}
			}

			if tt.emptyReviewed {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "reviewed"), 0o700))
			}

			runner := &fakeRunner{err: map[string]error{"memory-import": tt.importErr}}
			sync := memory.NewSync(runner, dir, "gitleaks", time.Now, slog.New(slog.DiscardHandler))

			// when
			err := sync.Restore(context.Background(), tt.reviewed)

			// then
			if tt.wantErr != nil || tt.wantErrPrefix != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					require.Empty(t, runner.calls)
				}

				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				for _, hint := range tt.wantHints {
					require.Contains(t, err.Error(), hint)
				}

				return
			}

			require.NoError(t, err)
			require.Len(t, runner.calls, 1)
			require.Equal(t, "memory-import", runner.calls[0].verb)
			require.Empty(t, runner.calls[0].args)

			got := map[string]string{}
			tr := tar.NewReader(bytes.NewReader(runner.calls[0].stdin))
			for {
				hdr, err := tr.Next()
				if errors.Is(err, io.EOF) {
					break
				}

				require.NoError(t, err)
				require.Equal(t, byte(tar.TypeReg), hdr.Typeflag)

				data, err := io.ReadAll(tr)
				require.NoError(t, err)

				got[hdr.Name] = string(data)
			}

			require.Equal(t, map[string]string{
				"projects/p/memory/MEMORY.md": tt.wantBody,
				"claude-mem/claude-mem.sql":   tt.wantBody,
			}, got)
		})
	}
}
