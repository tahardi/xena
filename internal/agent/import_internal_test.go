package agent

import (
	"archive/tar"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type member struct {
	name     string
	typeflag byte
	body     string
	linkname string
}

func buildTar(t *testing.T, members ...member) string {
	t.Helper()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	for _, m := range members {
		h := &tar.Header{Name: m.name, Typeflag: m.typeflag, Mode: 0o644, Linkname: m.linkname}
		if m.typeflag == tar.TypeReg {
			h.Size = int64(len(m.body))
		}

		require.NoError(t, tw.WriteHeader(h))
		_, err := tw.Write([]byte(m.body))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())

	return buf.String()
}

var dbPath = filepath.Join(".claude-mem", "claude-mem.db")

func querySQLite(t *testing.T, h harness, query string) string {
	t.Helper()

	db := filepath.Join(h.agent.home, dbPath)

	// #nosec G204 -- the binary is the harness's sqlite3 and the database is a temp file this test made.
	out, err := exec.CommandContext(t.Context(), h.agent.sqlite, "-readonly", db, query).Output()
	require.NoError(t, err)

	return string(out)
}

func TestAgent_importMemory(t *testing.T) {
	validTar := []member{
		{name: "projects/", typeflag: tar.TypeDir},
		{name: "projects/p1/", typeflag: tar.TypeDir},
		{name: "projects/p1/memory/", typeflag: tar.TypeDir},
		{name: "projects/p1/memory/m.md", typeflag: tar.TypeReg, body: "memory"},
		{name: "claude-mem/claude-mem.sql", typeflag: tar.TypeReg, body: "CREATE TABLE t(x);\n"},
	}

	tests := []struct {
		name      string
		members   []member
		setup     func(t *testing.T, h harness)
		wantFiles []string
		wantErr   error
		wantFail  bool
		absent    []string
		verify    func(t *testing.T, h harness)
	}{
		{
			name:      "happy path - memory and database",
			members:   validTar,
			wantFiles: []string{".claude/projects/p1/memory/m.md", ".claude-mem/claude-mem.db"},
		},
		{
			name:      "happy path - memory without database",
			members:   validTar[:4],
			wantFiles: []string{".claude/projects/p1/memory/m.md"},
			absent:    []string{".claude-mem/claude-mem.db"},
		},
		{
			name:      "happy path - empty memory dir does not block",
			members:   validTar,
			wantFiles: []string{".claude/projects/p1/memory/m.md"},
			setup: func(t *testing.T, h harness) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Join(h.agent.home, ".claude", "projects", "p1", "memory"), 0o700))
			},
		},
		{
			name:    "error - database exists",
			members: validTar,
			wantErr: ErrMemoryExists,
			setup: func(t *testing.T, h harness) {
				t.Helper()
				writeFile(t, filepath.Join(h.agent.home, ".claude-mem", "claude-mem.db"), "")
			},
		},
		{
			name:    "error - memory file exists",
			members: validTar,
			wantErr: ErrMemoryExists,
			absent:  []string{".claude-mem/claude-mem.db"},
			setup: func(t *testing.T, h harness) {
				t.Helper()
				writeFile(t, filepath.Join(h.agent.home, ".claude", "projects", "p2", "memory", "m.md"), "")
			},
		},
		{
			name:    "error - parent traversal",
			members: []member{{name: "../outside", typeflag: tar.TypeReg, body: "x"}},
			wantErr: ErrUnsafeArchive,
		},
		{
			name:    "error - absolute path",
			members: []member{{name: "/outside", typeflag: tar.TypeReg, body: "x"}},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "error - symlink member",
			members: []member{
				{name: "projects/p1/memory/MEMORY.md", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
			},
			wantErr: ErrUnsafeArchive,
			absent:  []string{".claude/projects/p1/memory/MEMORY.md"},
		},
		{
			name: "error - hardlink member",
			members: []member{
				{name: "projects/p1/memory/m.md", typeflag: tar.TypeReg, body: "memory"},
				{name: "projects/p1/memory/h.md", typeflag: tar.TypeLink, linkname: "projects/p1/memory/m.md"},
			},
			wantErr: ErrUnsafeArchive,
			absent:  []string{".claude/projects/p1/memory/m.md"},
		},
		{
			name:      "happy path - full-text table answers a search",
			members:   []member{{name: "claude-mem/claude-mem.sql", typeflag: tar.TypeReg, body: ftsDump}},
			wantFiles: []string{dbPath},
			verify: func(t *testing.T, h harness) {
				t.Helper()

				got := querySQLite(t, h, "SELECT rowid FROM observations_fts WHERE observations_fts MATCH 'delta';")
				require.Equal(t, "2\n", got)
				require.Empty(t, h.stderr.String())
			},
		},
		{
			name: "error - repair of an allowed table fails",
			members: []member{{
				name:     "claude-mem/claude-mem.sql",
				typeflag: tar.TypeReg,
				body:     strings.Replace(ftsDump, "content=''observations''", "content=''missing''", 1),
			}},
			wantFail: true,
			verify: func(t *testing.T, h harness) {
				t.Helper()

				require.Contains(t, h.stderr.String(), "no such table: main.missing")
			},
		},
		{
			name: "error - crafted virtual table is refused",
			members: []member{{
				name:     "claude-mem/claude-mem.sql",
				typeflag: tar.TypeReg,
				body:     strings.Replace(ftsDump, "USING fts5(", "USING fts4(", 1),
			}},
			wantErr: ErrUnsafeSchema,
			verify: func(t *testing.T, h harness) {
				t.Helper()

				got := querySQLite(t, h, "SELECT count(*) FROM sqlite_schema WHERE name = 'observations_fts';")
				require.Equal(t, "0\n", got)
				require.Contains(t, h.stderr.String(), "Parse error near line")
			},
		},
		{
			name: "error - sql dot-command does not run",
			members: []member{
				{name: "claude-mem/claude-mem.sql", typeflag: tar.TypeReg, body: ".shell touch PWNED\n"},
			},
			wantFail: true,
			verify: func(t *testing.T, h harness) {
				t.Helper()

				require.Contains(t, h.stderr.String(), "cannot run .shell in safe mode")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, buildTar(t, tt.members...))
			if tt.setup != nil {
				tt.setup(t, h)
			}

			// when
			err := h.agent.importMemory(t.Context())

			// then
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			case tt.wantFail:
				require.Error(t, err)
			default:
				require.NoError(t, err)
			}

			for _, name := range tt.wantFiles {
				require.FileExists(t, filepath.Join(h.agent.home, name))
			}

			for _, name := range tt.absent {
				require.NoFileExists(t, filepath.Join(h.agent.home, name))
			}

			outside, err := filepath.Glob(filepath.Join(h.tmp, "outside"))
			require.NoError(t, err)
			require.Empty(t, outside)

			pwned, err := filepath.Glob(filepath.Join(h.tmp, "*", "*", "PWNED"))
			require.NoError(t, err)
			require.Empty(t, pwned)
			require.NoFileExists(t, filepath.Join(h.agent.home, "PWNED"))

			if tt.verify != nil {
				tt.verify(t, h)
			}

			leftover, err := filepath.Glob(filepath.Join(h.agent.home, ".xena-import-*"))
			require.NoError(t, err)
			require.Empty(t, leftover)
		})
	}
}
