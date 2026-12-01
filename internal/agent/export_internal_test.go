package agent

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const seededRows = 50

func readMembers(t *testing.T, r io.Reader) (map[string]byte, map[string][]byte) {
	t.Helper()

	members := map[string]byte{}
	bodies := map[string][]byte{}
	tr := tar.NewReader(r)

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return members, bodies
		}

		require.NoError(t, err)
		members[h.Name] = h.Typeflag

		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		bodies[h.Name] = body
	}
}

func runSqlite(t *testing.T, db string, args ...string) string {
	t.Helper()

	// #nosec G204 -- the database path and SQL come from this test file only.
	out, err := exec.CommandContext(t.Context(), "sqlite3", append([]string{db}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))

	return strings.TrimSpace(string(out))
}

func seedDatabase(t *testing.T, home string) string {
	t.Helper()

	db := filepath.Join(home, ".claude-mem", "claude-mem.db")
	require.NoError(t, os.MkdirAll(filepath.Dir(db), 0o700))

	values := make([]string, 0, seededRows)
	for i := range seededRows {
		values = append(values, fmt.Sprintf("(%d, 'note %d')", i, i))
	}

	runSqlite(
		t,
		db,
		".filectrl persist_wal 1",
		"PRAGMA journal_mode=WAL",
		"CREATE TABLE notes(id INTEGER PRIMARY KEY, body TEXT)",
		"INSERT INTO notes VALUES "+strings.Join(values, ", "),
	)

	require.FileExists(t, db+"-wal")
	require.FileExists(t, db+"-shm")

	return db
}

func startWriter(t *testing.T, db string) func() {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "sqlite3", db)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_, _ = io.WriteString(stdin, ".timeout 5000\nPRAGMA synchronous=OFF;\n")
		for i := seededRows; ctx.Err() == nil; i++ {
			if _, err := fmt.Fprintf(stdin, "INSERT INTO notes VALUES (%d, 'note %d');\n", i, i); err != nil {
				return
			}
		}
	}()

	require.Eventually(t, func() bool {
		out, err := exec.CommandContext(t.Context(), "sqlite3", db, "SELECT count(*) FROM notes").Output()
		if err != nil {
			return false
		}

		got, err := strconv.Atoi(strings.TrimSpace(string(out)))

		return err == nil && got > seededRows
	}, 5*time.Second, 10*time.Millisecond)

	return func() {
		cancel()
		<-done
		_ = stdin.Close()
		require.NoError(t, cmd.Wait())

		got, err := strconv.Atoi(runSqlite(t, db, "SELECT count(*) FROM notes"))
		require.NoError(t, err)
		require.Greater(t, got, seededRows)
	}
}

func requireDump(t *testing.T, body []byte) {
	t.Helper()

	text := string(body)
	require.True(t, strings.HasPrefix(text, "PRAGMA foreign_keys=OFF;"), text)
	require.Contains(t, text, "CREATE TABLE")

	for i := range seededRows {
		require.Contains(t, text, fmt.Sprintf("INSERT INTO notes VALUES(%d,'note %d');", i, i))
	}

	lines := strings.Split(strings.TrimSpace(text), "\n")
	require.Equal(t, "COMMIT;", lines[len(lines)-1])
}

func TestAgent_exportMemory(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, home string)
		writer      bool
		wantMembers []string
		notMembers  []string
		wantDump    bool
		wantBody    string
		wantErr     bool
	}{
		{
			name: "happy path - skips the vector index and settings",
			setup: func(t *testing.T, home string) {
				t.Helper()
				writeFile(t, filepath.Join(home, ".claude", "projects", "p1", "memory", "m.md"), "memory")
				writeFile(t, filepath.Join(home, ".claude-mem", "chroma", "x.bin"), "vectors")
				writeFile(t, filepath.Join(home, ".claude-mem", "settings.json"), "{}")
				writeFile(t, filepath.Join(home, ".claude-mem", "logs", "a.log"), "log")
			},
			wantMembers: []string{".claude/projects/p1/memory/m.md"},
			notMembers: []string{
				".claude-mem/chroma/x.bin",
				".claude-mem/settings.json",
				".claude-mem/logs/a.log",
			},
		},
		{
			name: "happy path - database dump",
			setup: func(t *testing.T, home string) {
				t.Helper()
				writeFile(t, filepath.Join(home, ".claude", "projects", "p1", "memory", "m.md"), "memory")
				seedDatabase(t, home)
			},
			wantMembers: []string{".claude/projects/p1/memory/m.md", dumpName},
			notMembers:  []string{dbName, dbName + "-wal", dbName + "-shm"},
			wantDump:    true,
		},
		{
			name: "happy path - skips symlinked database",
			setup: func(t *testing.T, home string) {
				t.Helper()
				other := filepath.Join(home, "other")
				seedDatabase(t, other)
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude-mem"), 0o700))
				require.NoError(t, os.Symlink(filepath.Join(other, dbName), filepath.Join(home, dbName)))
			},
			notMembers: []string{dbName, dumpName},
		},
		{
			name: "happy path - dump while a writer commits",
			setup: func(t *testing.T, home string) {
				t.Helper()
				seedDatabase(t, home)
			},
			writer:      true,
			wantMembers: []string{dumpName},
			notMembers:  []string{dbName, dbName + "-wal", dbName + "-shm"},
			wantDump:    true,
		},
		{
			name: "happy path - empty database dumps with no tables",
			setup: func(t *testing.T, home string) {
				t.Helper()
				db := filepath.Join(home, dbName)
				require.NoError(t, os.MkdirAll(filepath.Dir(db), 0o700))
				runSqlite(t, db, "PRAGMA journal_mode=WAL")
			},
			wantMembers: []string{dumpName},
			wantBody:    "PRAGMA foreign_keys=OFF;\nBEGIN TRANSACTION;\nCOMMIT;\n",
		},
		{
			name: "error - database is not a database",
			setup: func(t *testing.T, home string) {
				t.Helper()
				junk := make([]byte, 4096)
				_, _ = rand.Read(junk)
				writeFile(t, filepath.Join(home, dbName), string(junk))
			},
			wantErr: true,
		},
		{
			name:  "happy path - nothing to export",
			setup: func(*testing.T, string) {},
		},
		{
			name: "happy path - skips other home files",
			setup: func(t *testing.T, home string) {
				t.Helper()
				writeFile(t, filepath.Join(home, ".claude", "projects", "p1", "transcript.jsonl"), "chat")
				writeFile(t, filepath.Join(home, ".config", "xena", "github-token"), "tok-fake-1")
			},
			notMembers: []string{".claude/projects/p1/transcript.jsonl", ".config/xena/github-token"},
		},
		{
			name: "happy path - skips symlinks",
			setup: func(t *testing.T, home string) {
				t.Helper()
				token := filepath.Join(home, ".config", "xena", "github-token")
				writeFile(t, token, "tok-fake-1")
				memory := filepath.Join(home, ".claude", "projects", "p1", "memory")
				require.NoError(t, os.MkdirAll(memory, 0o700))
				require.NoError(t, os.Symlink(token, filepath.Join(memory, "link.md")))
				require.NoError(t, os.Symlink(filepath.Join(home, ".config"), filepath.Join(home, ".claude-mem")))
			},
			notMembers: []string{".claude/projects/p1/memory/link.md", ".claude-mem/xena/github-token"},
		},
		{
			name: "happy path - skips symlinked memory dir",
			setup: func(t *testing.T, home string) {
				t.Helper()
				writeFile(t, filepath.Join(home, ".config", "xena", "github-token"), "tok-fake-1")
				project := filepath.Join(home, ".claude", "projects", "p1")
				require.NoError(t, os.MkdirAll(project, 0o700))
				require.NoError(t, os.Symlink(filepath.Join(home, ".config", "xena"), filepath.Join(project, "memory")))
			},
			notMembers: []string{".claude/projects/p1/memory/github-token", ".claude/projects/p1/memory"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, "")
			tt.setup(t, h.agent.home)

			stopWriter := func() {}
			if tt.writer {
				stopWriter = startWriter(t, filepath.Join(h.agent.home, dbName))
			}

			// when
			err := h.agent.exportMemory(context.Background())
			stopWriter()

			// then
			entries, readErr := os.ReadDir(h.agent.home)
			require.NoError(t, readErr)
			for _, e := range entries {
				require.False(t, strings.HasPrefix(e.Name(), ".xena-export-"), e.Name())
			}

			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)

			members, bodies := readMembers(t, h.stdout)
			for _, name := range tt.wantMembers {
				require.Equal(t, byte(tar.TypeReg), members[name], name)
			}

			for _, name := range tt.notMembers {
				require.NotContains(t, members, name)
			}

			if tt.wantDump {
				requireDump(t, bodies[dumpName])
			}

			if tt.wantBody != "" {
				require.Equal(t, tt.wantBody, string(bodies[dumpName]))
			}

			if tt.wantMembers == nil && tt.notMembers == nil {
				require.Empty(t, members)
			}
		})
	}
}
