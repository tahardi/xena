package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/audit"
	"github.com/tahardi/xena/internal/backup"
	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/inventory"
)

const (
	seededBackup   = "version: 1\nmount: /mnt/backup\n"
	newAppSettings = `{"version":1,"app_id":11,"installation_id":22,"repos":["xena"]}`
)

var (
	errTestNoTouch   = errors.New("no touch")
	errTestNoSystemd = errors.New("no systemd")
)

func TestRunConfig(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		remove        string
		backupFile    string
		backupMode    os.FileMode
		fromShow      bool
		stdin         string
		touchErr      error
		restartErr    error
		check         func(t *testing.T, out []byte)
		checkDir      func(t *testing.T, dir string)
		wantCalls     []string
		wantErr       error
		wantErrPrefix string
	}{
		{
			name: "happy path - show prints every file",
			args: []string{"show", "--json"},
			check: func(t *testing.T, out []byte) {
				t.Helper()

				shown := decodeShown(t, out)
				assert.Equal(t, configJSONVersion, shown.Version)
				for _, name := range []string{"audit", "backup", "inventory", "github-app"} {
					entry := shown.Files[name]
					assert.True(t, strings.HasSuffix(entry.Path, name+".yaml"), name)
					assert.True(t, entry.Exists, name)
					assert.Empty(t, entry.Error, name)
				}

				var app github.AppConfig
				require.NoError(t, json.Unmarshal(shown.Files["github-app"].Settings, &app))
				assert.Equal(t, int64(12345), app.AppID)

				assert.Contains(t, string(shown.Files["audit"].Settings), `"check_timeout":120000000000`)

				var inv inventory.Inventory
				require.NoError(t, json.Unmarshal(shown.Files["inventory"].Settings, &inv))
				assert.Equal(t, "github-app-key", inv.Entries[0].Name)
			},
		},
		{
			name:   "happy path - show reports a missing file",
			args:   []string{"show", "--json"},
			remove: "backup.yaml",
			check: func(t *testing.T, out []byte) {
				t.Helper()

				shown := decodeShown(t, out)
				assert.False(t, shown.Files["backup"].Exists)
				assert.NotEmpty(t, shown.Files["backup"].Error)

				for _, name := range []string{"audit", "inventory", "github-app"} {
					entry := shown.Files[name]
					assert.Empty(t, entry.Error, name)
					assert.NotEmpty(t, entry.Settings, name)
				}
			},
		},
		{
			name:       "happy path - show reports an invalid file",
			args:       []string{"show", "--json"},
			backupFile: "version: 1\nmount: relative\n",
			check: func(t *testing.T, out []byte) {
				t.Helper()

				shown := decodeShown(t, out)
				assert.True(t, shown.Files["backup"].Exists)
				assert.Contains(t, shown.Files["backup"].Error, backup.ErrInvalidMount.Error())
				assert.Empty(t, shown.Files["backup"].Settings)

				for _, name := range []string{"audit", "inventory", "github-app"} {
					assert.Empty(t, shown.Files[name].Error, name)
					assert.NotEmpty(t, shown.Files[name].Settings, name)
				}
			},
		},
		{name: "error - show without json", args: []string{"show"}, wantErr: errConfigUsage},
		{
			name:  "happy path - set saves and keeps a backup",
			args:  []string{"set", "backup"},
			stdin: `{"version":1,"mount":"/mnt/other"}`,
			check: func(t *testing.T, out []byte) {
				t.Helper()

				saved := decodeSaved(t, out)
				assert.Equal(t, configJSONVersion, saved.Version)
				assert.True(t, strings.HasSuffix(saved.Saved, "/backup.yaml"))
				assert.True(t, strings.HasSuffix(saved.Backup, "/backup.yaml.bak"))
				assert.False(t, saved.TokendRestarted)
			},
			checkDir: func(t *testing.T, dir string) {
				t.Helper()

				cfg, err := backup.LoadConfig(filepath.Join(dir, "backup.yaml"))
				require.NoError(t, err)
				assert.Equal(t, "/mnt/other", cfg.Mount)
				assertConfigMode(t, filepath.Join(dir, "backup.yaml"))

				old, err := os.ReadFile(filepath.Join(dir, "backup.yaml.bak"))
				require.NoError(t, err)
				assert.Equal(t, seededBackup, string(old))
				assertConfigMode(t, filepath.Join(dir, "backup.yaml.bak"))
			},
		},
		{
			name:   "happy path - set creates a missing file",
			args:   []string{"set", "backup"},
			remove: "backup.yaml",
			stdin:  `{"version":1,"mount":"/mnt/other"}`,
			check: func(t *testing.T, out []byte) {
				t.Helper()

				assert.Empty(t, decodeSaved(t, out).Backup)
			},
			checkDir: func(t *testing.T, dir string) {
				t.Helper()

				assertConfigMode(t, filepath.Join(dir, "backup.yaml"))
				assert.NoFileExists(t, filepath.Join(dir, "backup.yaml.bak"))
			},
		},
		{
			name:       "happy path - set keeps the mode of the old file",
			args:       []string{"set", "backup"},
			stdin:      `{"version":1,"mount":"/mnt/other"}`,
			backupMode: 0o640,
			check:      func(*testing.T, []byte) {},
			checkDir: func(t *testing.T, dir string) {
				t.Helper()

				for _, name := range []string{"backup.yaml", "backup.yaml.bak"} {
					info, err := os.Stat(filepath.Join(dir, name))
					require.NoError(t, err)
					assert.Equal(t, os.FileMode(0o640), info.Mode().Perm(), name)
				}
			},
		},
		{
			name:     "happy path - set saves the audit settings show printed",
			args:     []string{"set", "audit"},
			fromShow: true,
			check:    func(*testing.T, []byte) {},
			checkDir: func(t *testing.T, dir string) {
				t.Helper()

				assertSameAsBackup(t, dir, "audit", func(path string) (any, error) { return audit.LoadConfig(path) })
			},
		},
		{
			name:     "happy path - set saves the inventory show printed",
			args:     []string{"set", "inventory"},
			fromShow: true,
			check:    func(*testing.T, []byte) {},
			checkDir: func(t *testing.T, dir string) {
				t.Helper()

				assertSameAsBackup(t, dir, "inventory", func(path string) (any, error) { return inventory.Load(path) })
			},
		},
		{
			name:  "happy path - set allows a trailing newline",
			args:  []string{"set", "backup"},
			stdin: "{\"version\":1,\"mount\":\"/mnt/other\"}\n",
			check: func(t *testing.T, out []byte) {
				t.Helper()

				assert.True(t, strings.HasSuffix(decodeSaved(t, out).Saved, "/backup.yaml"))
			},
		},
		{
			name:          "error - set rejects trailing data",
			args:          []string{"set", "backup"},
			stdin:         `{"version":1,"mount":"/mnt/other"}{"oops":1}`,
			wantErrPrefix: "decoding backup settings from stdin",
			checkDir:      assertBackupUnchanged,
		},
		{
			name:     "error - set rejects oversized input",
			args:     []string{"set", "backup"},
			stdin:    `{"version":1,"mount":"/mnt/other"}` + strings.Repeat(" ", configStdinLimit) + `{"oops":1}`,
			wantErr:  errConfigTooLarge,
			checkDir: assertBackupUnchanged,
		},
		{
			name:     "error - set rejects invalid settings",
			args:     []string{"set", "backup"},
			stdin:    `{"version":1,"mount":"relative"}`,
			wantErr:  backup.ErrInvalidMount,
			checkDir: assertBackupUnchanged,
		},
		{
			name:          "error - set rejects unknown fields",
			args:          []string{"set", "backup"},
			stdin:         `{"version":1,"mount":"/mnt/other","extra":true}`,
			wantErrPrefix: "decoding backup settings from stdin",
			checkDir:      assertBackupUnchanged,
		},
		{
			name:     "error - set rejects a newer version",
			args:     []string{"set", "backup"},
			stdin:    `{"version":2,"mount":"/mnt/other"}`,
			wantErr:  config.ErrUnknownVersion,
			checkDir: assertBackupUnchanged,
		},
		{
			name:    "error - set rejects an unknown file",
			args:    []string{"set", "vm"},
			stdin:   `{"version":1}`,
			wantErr: errUnknownConfigFile,
		},
		{
			name:      "happy path - set github-app touches then restarts",
			args:      []string{"set", "github-app"},
			stdin:     newAppSettings,
			wantCalls: []string{"touch", "restart"},
			check: func(t *testing.T, out []byte) {
				t.Helper()

				saved := decodeSaved(t, out)
				assert.True(t, saved.TokendRestarted)
				assert.True(t, strings.HasSuffix(saved.Backup, "/github-app.yaml.bak"))
			},
			checkDir: assertAppSaved,
		},
		{
			name:          "error - set github-app without a touch",
			args:          []string{"set", "github-app"},
			stdin:         newAppSettings,
			touchErr:      errTestNoTouch,
			wantCalls:     []string{"touch"},
			wantErrPrefix: "confirming touch for github-app",
			checkDir:      assertAppUnchanged,
		},
		{
			name:     "error - set github-app with a bad config",
			args:     []string{"set", "github-app"},
			stdin:    `{"version":1,"app_id":0,"installation_id":22,"repos":["xena"]}`,
			wantErr:  github.ErrMissingID,
			checkDir: assertAppUnchanged,
		},
		{
			name:          "error - set github-app restart fails",
			args:          []string{"set", "github-app"},
			stdin:         newAppSettings,
			restartErr:    errTestNoSystemd,
			wantCalls:     []string{"touch", "restart"},
			wantErrPrefix: "restarting xena-tokend after saving",
			checkDir:      assertAppSaved,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := seedConfigDir(t)

			if tt.backupFile != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "backup.yaml"), []byte(tt.backupFile), 0o600))
			}

			if tt.backupMode != 0 {
				require.NoError(t, os.Chmod(filepath.Join(dir, "backup.yaml"), tt.backupMode))
			}

			if tt.remove != "" {
				require.NoError(t, os.Remove(filepath.Join(dir, tt.remove)))
			}

			var out bytes.Buffer
			var calls []string
			deps := configDeps{
				dir: dir,
				in:  strings.NewReader(tt.stdin),
				out: &out,
				touch: func(context.Context) error {
					calls = append(calls, "touch")
					return tt.touchErr
				},
				restart: func(context.Context) error {
					calls = append(calls, "restart")
					return tt.restartErr
				},
			}

			if tt.fromShow {
				deps.in = shownSettings(t, dir, tt.args[1])
			}

			// when
			err := runConfig(context.Background(), tt.args, deps)

			// then
			assert.Equal(t, tt.wantCalls, calls)
			assertNoCheckFiles(t, dir)
			if tt.checkDir != nil {
				tt.checkDir(t, dir)
			}

			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, out.String())
			case tt.wantErrPrefix != "":
				require.Error(t, err)
				assert.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				assert.Empty(t, out.String())
			default:
				require.NoError(t, err)
				tt.check(t, out.Bytes())
			}
		})
	}
}

func seedConfigDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	files := map[string][]byte{"backup.yaml": []byte(seededBackup)}
	for _, name := range []string{"audit", "inventory", "github-app"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "config", name+".example.yaml"))
		require.NoError(t, err)

		files[name+".yaml"] = data
	}

	files["audit.yaml"] = bytes.Replace(
		files["audit.yaml"],
		[]byte("/home/example/Documents/vault"),
		[]byte(t.TempDir()),
		1,
	)
	files["audit.yaml"] = bytes.Replace(
		files["audit.yaml"],
		[]byte("/home/example/Documents/code/dotclaude"),
		[]byte(t.TempDir()),
		1,
	)

	for name, data := range files {
		// #nosec G703 -- the names are fixed above and the folder is the test's own temp folder.
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}

	return dir
}

func assertBackupUnchanged(t *testing.T, dir string) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, "backup.yaml"))
	require.NoError(t, err)
	assert.Equal(t, seededBackup, string(data))
	assert.NoFileExists(t, filepath.Join(dir, "backup.yaml.bak"))
}

func assertConfigMode(t *testing.T, path string) {
	t.Helper()

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func assertAppSaved(t *testing.T, dir string) {
	t.Helper()

	cfg, err := github.LoadAppConfig(filepath.Join(dir, "github-app.yaml"))
	require.NoError(t, err)
	assert.Equal(t, int64(11), cfg.AppID)
	assert.FileExists(t, filepath.Join(dir, "github-app.yaml.bak"))
}

func assertAppUnchanged(t *testing.T, dir string) {
	t.Helper()

	want, err := os.ReadFile(filepath.Join("..", "..", "config", "github-app.example.yaml"))
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dir, "github-app.yaml"))
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))
	assert.NoFileExists(t, filepath.Join(dir, "github-app.yaml.bak"))
}

func decodeShown(t *testing.T, out []byte) configShown {
	t.Helper()

	var shown configShown
	require.NoError(t, json.Unmarshal(out, &shown))

	return shown
}

func decodeSaved(t *testing.T, out []byte) configSaved {
	t.Helper()

	var saved configSaved
	require.NoError(t, json.Unmarshal(out, &saved))

	return saved
}

func shownSettings(t *testing.T, dir, name string) *bytes.Reader {
	t.Helper()

	var out bytes.Buffer
	require.NoError(t, runConfig(context.Background(), []string{"show", "--json"}, configDeps{dir: dir, out: &out}))

	return bytes.NewReader(decodeShown(t, out.Bytes()).Files[name].Settings)
}

func assertSameAsBackup(t *testing.T, dir, name string, load func(path string) (any, error)) {
	t.Helper()

	want, err := load(filepath.Join(dir, name+".yaml.bak"))
	require.NoError(t, err)

	got, err := load(filepath.Join(dir, name+".yaml"))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func assertNoCheckFiles(t *testing.T, dir string) {
	t.Helper()

	left, err := filepath.Glob(filepath.Join(dir, ".*.check-*"))
	require.NoError(t, err)
	assert.Empty(t, left)
}
