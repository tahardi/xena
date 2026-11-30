package backup_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/backup"
)

const mountLine = "36 25 8:17 / /media/test/xena-backup rw,nosuid shared:1 - ext4 /dev/sdb1 rw\n"

func TestIsMountPoint(t *testing.T) {
	tests := []struct {
		name      string
		mountinfo string
		missing   bool
		path      string
		want      bool
		wantErr   string
	}{
		{name: "happy path - mount point", mountinfo: mountLine, path: "/media/test/xena-backup", want: true},
		{name: "happy path - parent is not", mountinfo: mountLine, path: "/media/test", want: false},
		{
			name:      "happy path - escaped space",
			mountinfo: "37 25 8:18 / /media/test/xena\\040backup rw - ext4 /dev/sdc1 rw\n",
			path:      "/media/test/xena backup",
			want:      true,
		},
		{name: "error - missing mountinfo", missing: true, path: "/media/test", wantErr: "reading mountinfo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			file := filepath.Join(t.TempDir(), "mountinfo")
			if !tt.missing {
				require.NoError(t, os.WriteFile(file, []byte(tt.mountinfo), 0o600))
			}

			// when
			got, err := backup.IsMountPoint(file, tt.path)

			// then
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPrune(t *testing.T) {
	tests := []struct {
		name        string
		files       []string
		readOnly    bool
		wantDeleted []string
		wantErr     string
	}{
		{
			name:        "happy path - keeps 30 daily and 2 monthly",
			files:       archives("2026-08-01", "2026-10-24"),
			wantDeleted: without(archives("2026-08-01", "2026-09-24"), archiveName("2026-09-24"), archiveName("2026-08-31")),
		},
		{name: "happy path - fewer than 30", files: archives("2026-10-05", "2026-10-24")},
		{
			name: "happy path - newest of the 2 newest older months",
			files: append(
				archives("2026-09-25", "2026-10-24"),
				archiveName("2026-06-15"),
				archiveName("2026-06-01"),
				archiveName("2026-05-10"),
				archiveName("2026-04-01"),
			),
			wantDeleted: []string{archiveName("2026-06-01"), archiveName("2026-04-01")},
		},
		{
			name:  "happy path - other files untouched",
			files: append(archives("2026-08-01", "2026-10-24"), "notes.txt", "xena-2026-13-01.tar.age"),
			wantDeleted: without(
				archives("2026-08-01", "2026-09-24"),
				archiveName("2026-09-24"),
				archiveName("2026-08-31"),
			),
		},
		{
			name:     "error - read-only folder",
			files:    archives("2026-08-01", "2026-10-24"),
			readOnly: true,
			wantErr:  "pruning backups",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			for _, name := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
			}

			if tt.readOnly {
				require.NoError(t, os.Chmod(dir, 0o500))
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			}

			// when
			deleted, err := backup.Prune(dir)

			// then
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.ElementsMatch(t, tt.wantDeleted, deleted)

			for _, name := range tt.files {
				_, err := os.Stat(filepath.Join(dir, name))
				assert.Equal(t, !slices.Contains(tt.wantDeleted, name), err == nil, name)
			}
		})
	}
}

func archives(from, to string) []string {
	start, _ := time.Parse(time.DateOnly, from)
	end, _ := time.Parse(time.DateOnly, to)

	var names []string
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		names = append(names, archiveName(day.Format(time.DateOnly)))
	}

	return names
}

func archiveName(day string) string {
	return "xena-" + day + ".tar.age"
}

func without(names []string, drop ...string) []string {
	var out []string
	for _, name := range names {
		if !slices.Contains(drop, name) {
			out = append(out, name)
		}
	}

	return out
}

func TestBackup_Run(t *testing.T) {
	tests := []struct {
		name         string
		notMounted   bool
		unreadable   bool
		noRecipients bool
		runs         int
		wantErr      error
		wantMessage  string
		wantContain  string
	}{
		{name: "happy path - writes encrypted archive", runs: 1},
		{name: "happy path - second run replaces archive", runs: 2},
		{
			name:        "error - not mounted",
			notMounted:  true,
			runs:        1,
			wantErr:     backup.ErrNotMounted,
			wantMessage: "refusing backup: /x is not a mount point: backup drive not mounted",
		},
		{name: "error - unreadable file", unreadable: true, runs: 1, wantContain: "reading"},
		{name: "error - age fails", noRecipients: true, runs: 1, wantContain: "encrypting backup"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			keys := newKeys(t)
			b := newBackup(t, keys)

			if tt.notMounted {
				b.Mount = "/x"
			}

			if tt.noRecipients {
				b.RecipientsFile = filepath.Join(t.TempDir(), "missing.txt")
			}

			var (
				path string
				err  error
			)

			// when
			for run := range tt.runs {
				inventory := filepath.Join(b.Sources[1].Dir, "inventory.yaml")
				writeFile(t, inventory, "repos: ["+strconv.Itoa(run)+"]\n")
				if tt.unreadable {
					require.NoError(t, os.Chmod(inventory, 0))
				}

				path, err = b.Run(t.Context())
			}

			// then
			outDir := filepath.Join(b.Mount, "xena-backups")
			if tt.wantErr != nil || tt.wantContain != "" {
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					require.EqualError(t, err, tt.wantMessage)
				}

				require.ErrorContains(t, err, tt.wantContain)

				entries, _ := os.ReadDir(outDir)
				assert.Empty(t, entries)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, filepath.Join(outDir, "xena-2026-10-24.tar.age"), path)

			info, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

			entries, err := os.ReadDir(outDir)
			require.NoError(t, err)
			assert.Len(t, entries, 1)

			files := decryptFiles(t, keys, path)
			names := make([]string, 0, len(files))
			for _, f := range files {
				names = append(names, f.name)
			}

			assert.Equal(t, []string{
				"secrets/github-app-key.age",
				"config/inventory.yaml",
				"state/vault-2026-10-24.jsonl",
				"proxy/proxy-2026-10-24.jsonl",
				"MANIFEST.sha256",
			}, names)
			assert.Equal(t, "repos: ["+strconv.Itoa(tt.runs-1)+"]\n", files[1].body)
			assert.Len(t, strings.Split(strings.TrimSpace(files[4].body), "\n"), 4)
		})
	}
}

type keyPair struct {
	identity   string
	recipients string
}

type tarFile struct {
	name string
	body string
}

func newKeys(t *testing.T) keyPair {
	t.Helper()

	dir := t.TempDir()
	keys := keyPair{identity: filepath.Join(dir, "identity.txt"), recipients: filepath.Join(dir, "recipients.txt")}

	// #nosec G204 -- the identity path is a temp file this test made.
	require.NoError(t, exec.CommandContext(t.Context(), "age-keygen", "-o", keys.identity).Run())

	// #nosec G204 -- the identity path is a temp file this test made.
	out, err := exec.CommandContext(t.Context(), "age-keygen", "-y", keys.identity).Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keys.recipients, out, 0o600))

	return keys
}

func newBackup(t *testing.T, keys keyPair) backup.Backup {
	t.Helper()

	root := t.TempDir()
	mount := filepath.Join(root, "mount")
	require.NoError(t, os.Mkdir(mount, 0o700))

	sources := []backup.Source{
		{Name: "secrets", Dir: filepath.Join(root, "secrets")},
		{Name: "config", Dir: filepath.Join(root, "config")},
		{Name: "state", Dir: filepath.Join(root, "state")},
		{Name: "proxy", Dir: filepath.Join(root, "proxy")},
		{Name: "watch", Dir: filepath.Join(root, "watch")},
	}

	writeFile(t, filepath.Join(sources[0].Dir, "github-app-key.age"), "made-up-ciphertext")
	writeFile(t, filepath.Join(sources[1].Dir, "inventory.yaml"), "repos: []\n")
	writeFile(t, filepath.Join(sources[2].Dir, "vault-2026-10-24.jsonl"), "{\"event\":\"made-up\"}\n")
	writeFile(t, filepath.Join(sources[3].Dir, "proxy-2026-10-24.jsonl"), "{\"host\":\"example.com\"}\n")
	require.NoError(t, syscall.Mknod(filepath.Join(sources[2].Dir, "vault.sock"), syscall.S_IFSOCK|0o600, 0))

	mountinfo := filepath.Join(root, "mountinfo")
	writeFile(t, mountinfo, "36 25 8:17 / "+mount+" rw - ext4 /dev/sdb1 rw\n")

	return backup.Backup{
		Age:            "age",
		RecipientsFile: keys.recipients,
		Sources:        sources,
		Mount:          mount,
		MountInfo:      mountinfo,
		Now:            func() time.Time { return time.Date(2026, 10, 24, 2, 0, 0, 0, time.Local) },
		Logger:         slog.New(slog.DiscardHandler),
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func decryptFiles(t *testing.T, keys keyPair, archive string) []tarFile {
	t.Helper()

	// #nosec G204 -- the identity and archive paths are temp files this test made.
	out, err := exec.CommandContext(t.Context(), "age", "-d", "-i", keys.identity, archive).Output()
	require.NoError(t, err)

	var files []tarFile
	tr := tar.NewReader(bytes.NewReader(out))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}

		require.NoError(t, err)

		if h.Typeflag != tar.TypeReg {
			continue
		}

		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		files = append(files, tarFile{name: h.Name, body: string(body)})
	}
}

func encryptFiles(t *testing.T, keys keyPair, files []tarFile, header func(*tar.Header)) string {
	t.Helper()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(f.body))}
		if header != nil {
			header(h)
		}

		require.NoError(t, tw.WriteHeader(h))
		_, err := tw.Write([]byte(f.body))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())

	archive := filepath.Join(t.TempDir(), "hand-built.tar.age")
	// #nosec G204 -- the recipients and archive paths are temp files this test made.
	cmd := exec.CommandContext(t.Context(), "age", "-e", "-R", keys.recipients, "-o", archive)
	cmd.Stdin = &buf
	require.NoError(t, cmd.Run())

	return archive
}
