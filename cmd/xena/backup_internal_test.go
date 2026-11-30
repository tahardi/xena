package main

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/backup"
)

func TestRunBackupWith(t *testing.T) {
	tests := []struct {
		name      string
		args      func(p backupPaths) []string
		noConfig  bool
		config    string
		existing  []string
		wantOut   string
		wantErr   error
		wantText  string
		wantTouch []string
	}{
		{
			name:     "happy path - backs up and prunes",
			existing: append(backupDays("2026-09-24", 30), "2026-06-01", "2026-05-01", "2026-04-01"),
			wantOut: "{mount}/xena-backups/xena-2026-10-24.tar.age\n" +
				"deleted xena-2026-05-01.tar.age\n" +
				"deleted xena-2026-04-01.tar.age\n",
		},
		{name: "happy path - no backup config", noConfig: true},
		{name: "error - mount not set", config: "version: 1\n", wantErr: backup.ErrInvalidMount},
		{name: "error - relative mount", config: "version: 1\nmount: media/x\n", wantErr: backup.ErrInvalidMount},
		{
			name: "happy path - restore",
			args: func(p backupPaths) []string {
				return []string{"restore", p.archive, p.target, "--identity", p.identity}
			},
			wantOut:   "restored {archive} into {target}\n",
			wantTouch: []string{"Touch your YubiKey: to restore a backup"},
		},
		{
			name:      "happy path - verify",
			wantTouch: []string{"Touch your YubiKey: to verify a backup"},
			args:      func(p backupPaths) []string { return []string{"verify", p.archive, "--identity", p.identity} },
			wantOut:   "verified {archive}\n",
		},
		{
			name:      "happy path - verify with default identity",
			wantTouch: []string{"Touch your YubiKey: to verify a backup"},
			args:      func(p backupPaths) []string { return []string{"verify", p.archive} },
			wantOut:   "verified {archive}\n",
		},
		{
			name:    "error - restore without target",
			args:    func(p backupPaths) []string { return []string{"restore", p.archive} },
			wantErr: errBackupArgs,
		},
		{
			name:    "error - verify without archive",
			args:    func(backupPaths) []string { return []string{"verify"} },
			wantErr: errBackupArgs,
		},
		{
			name:    "error - unknown subcommand",
			args:    func(backupPaths) []string { return []string{"nope"} },
			wantErr: errUnknownCommand,
		},
		{
			name:     "error - control codes in an error are escaped",
			args:     func(backupPaths) []string { return []string{"\x1b]0;x\a"} },
			wantErr:  errUnknownCommand,
			wantText: `unknown command: backup \x1b]0;x\a`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			deps, out, mount := newBackupDeps(t)
			outDir := filepath.Join(mount, "xena-backups")

			for _, day := range tt.existing {
				require.NoError(t, os.MkdirAll(outDir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(outDir, "xena-"+day+".tar.age"), nil, 0o600))
			}

			if tt.noConfig {
				require.NoError(t, os.Remove(deps.ConfigFile))
			}

			if tt.config != "" {
				require.NoError(t, os.WriteFile(deps.ConfigFile, []byte(tt.config), 0o600))
			}

			paths := backupPaths{target: filepath.Join(t.TempDir(), "restore"), identity: deps.IdentityFile}

			var args []string
			if tt.args != nil {
				paths.archive = writeTestArchive(t, deps, mount)
				args = tt.args(paths)
			}

			// when
			err := runBackupWith(t.Context(), args, deps)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantText != "" {
				assert.Equal(t, tt.wantText, err.Error())
			}

			if tt.wantErr != nil {
				return
			}

			shower, ok := deps.Desktop.(*fakeShower)
			require.True(t, ok)
			assert.Equal(t, tt.wantTouch, shower.shown)

			want := strings.NewReplacer(
				"{mount}", mount,
				"{archive}", paths.archive,
				"{target}", paths.target,
			).Replace(tt.wantOut)
			assert.Equal(t, want, out.String())

			if tt.noConfig {
				assert.NoDirExists(t, outDir)
			}

			if tt.args != nil && tt.args(paths)[0] == "restore" {
				got, err := os.ReadFile(filepath.Join(paths.target, "config", "inventory.yaml"))
				require.NoError(t, err)
				assert.Equal(t, "repos: []\n", string(got))
			}
		})
	}
}

type backupPaths struct {
	archive  string
	target   string
	identity string
}

func backupDays(from string, n int) []string {
	start, _ := time.Parse(time.DateOnly, from)

	days := make([]string, 0, n)
	for i := range n {
		days = append(days, start.AddDate(0, 0, i).Format(time.DateOnly))
	}

	return days
}

func writeTestArchive(t *testing.T, deps backupDeps, mount string) string {
	t.Helper()

	b := backup.Backup{
		Age:            deps.Age,
		RecipientsFile: deps.RecipientsFile,
		Sources:        deps.Sources,
		Mount:          mount,
		MountInfo:      deps.MountInfo,
		Now:            deps.Now,
		Logger:         deps.Logger,
	}

	archive, err := b.Run(t.Context())
	require.NoError(t, err)

	return archive
}

func newBackupDeps(t *testing.T) (backupDeps, *bytes.Buffer, string) {
	t.Helper()

	root := t.TempDir()
	identity := filepath.Join(root, "identity.txt")
	recipients := filepath.Join(root, "recipients.txt")
	require.NoError(t, exec.CommandContext(t.Context(), "age-keygen", "-o", identity).Run())

	pub, err := exec.CommandContext(t.Context(), "age-keygen", "-y", identity).Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(recipients, pub, 0o600))

	mount := filepath.Join(root, "mount")
	require.NoError(t, os.Mkdir(mount, 0o700))

	configDir := filepath.Join(root, "config")
	require.NoError(t, os.Mkdir(configDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "inventory.yaml"), []byte("repos: []\n"), 0o600))

	configFile := filepath.Join(configDir, "backup.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte("version: 1\nmount: "+mount+"\n"), 0o600))

	mountinfo := filepath.Join(root, "mountinfo")
	require.NoError(t, os.WriteFile(mountinfo, []byte("36 25 8:17 / "+mount+" rw - ext4 /dev/sdb1 rw\n"), 0o600))

	out := &bytes.Buffer{}

	return backupDeps{
		Age:            "age",
		RecipientsFile: recipients,
		IdentityFile:   identity,
		ConfigFile:     configFile,
		Sources:        []backup.Source{{Name: "config", Dir: configDir}},
		MountInfo:      mountinfo,
		Out:            out,
		Prompt:         io.Discard,
		Desktop:        &fakeShower{},
		Now:            func() time.Time { return time.Date(2026, 10, 24, 2, 0, 0, 0, time.Local) },
		Logger:         slog.New(slog.DiscardHandler),
	}, out, mount
}
