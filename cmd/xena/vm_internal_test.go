package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/secrets"
	"github.com/tahardi/xena/internal/vm"
)

var errFakeCheck = errors.New("reading ssh key")

func TestMain(m *testing.M) {
	if err := os.Setenv("XENA_SECRETS_SOCKET", "/nonexistent/xena-test/secrets.sock"); err != nil {
		panic(err)
	}

	os.Exit(m.Run())
}

func TestRunVM(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantErr       error
		wantErrPrefix string
		vmIn          string
		setup         func(t *testing.T, configDir string)
	}{
		{name: "error - no subcommand", args: nil, wantErr: errUnknownCommand},
		{name: "error - unknown subcommand", args: []string{"bogus"}, wantErr: errUnknownCommand},
		{name: "error - snapshot without name", args: []string{"snapshot"}, wantErrPrefix: "checking arguments: "},
		{name: "error - restore without name", args: []string{"restore"}, wantErrPrefix: "checking arguments: "},
		{
			name:          "error - provision takes no arguments",
			args:          []string{"provision", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{
			name:          "error - provision without vm config",
			args:          []string{"provision"},
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - rebuild takes no arguments",
			args:          []string{"rebuild", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{name: "error - rebuild declined", args: []string{"rebuild"}, vmIn: "n\n", wantErr: errDeclined},
		{
			name:          "error - rebuild without vm config",
			args:          []string{"rebuild"},
			vmIn:          "y\n",
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - rebuild with yes skips the prompt",
			args:          []string{"rebuild", "--yes"},
			vmIn:          "n\n",
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - snapshot with a name and yes skips the prompt",
			args:          []string{"snapshot", "pre", "--yes"},
			vmIn:          "n\n",
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - check with json and an extra argument",
			args:          []string{"check", "--json", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{name: "error - start without vm config", args: []string{"start"}, wantErrPrefix: "loading vm config: "},
		{
			name:          "error - json on start",
			args:          []string{"start", "--json"},
			wantErr:       errJSONUnsupported,
			wantErrPrefix: "checking arguments: ",
		},
		{
			name:          "error - up with an unexpected argument",
			args:          []string{"up", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{
			name:          "error - check takes no arguments",
			args:          []string{"check", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{name: "error - check without vm config", args: []string{"check"}, wantErrPrefix: "loading vm config: "},
		{
			name:          "error - check with json without vm config",
			args:          []string{"check", "--json"},
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - update takes no arguments",
			args:          []string{"update", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{name: "error - update without vm config", args: []string{"update"}, wantErrPrefix: "loading vm config: "},
		{
			name:          "error - update with json without vm config",
			args:          []string{"update", "--json"},
			wantErrPrefix: "loading vm config: ",
		},
		{
			name:          "error - logs takes no arguments",
			args:          []string{"logs", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{name: "error - logs without vm config", args: []string{"logs"}, wantErrPrefix: "loading vm config: "},
		{name: "error - scratch without verb", args: []string{"scratch"}, wantErr: errUnknownCommand},
		{name: "error - scratch unknown verb", args: []string{"scratch", "bogus"}, wantErr: errUnknownCommand},
		{
			name:          "error - scratch build without scratch config",
			args:          []string{"scratch", "build"},
			wantErrPrefix: "checking scratch vm: ",
			setup: func(t *testing.T, configDir string) {
				t.Helper()

				require.NoError(t, os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte("version: 1\n"), 0o600))
			},
		},
		{
			name:          "error - instructions without commit",
			args:          []string{"instructions"},
			wantErr:       errMissingCommit,
			wantErrPrefix: "checking arguments: ",
		},
		{
			name:          "error - instructions extra argument",
			args:          []string{"instructions", "main", "extra"},
			wantErr:       errUnexpectedArgument,
			wantErrPrefix: "checking arguments: ",
		},
		{
			name:          "error - instructions without vm config",
			args:          []string{"instructions", "main"},
			wantErrPrefix: "loading vm config: ",
		},
		{name: "error - ssh with unknown argument", args: []string{"ssh", "uname"}, wantErr: errVMShellUsage},
		{name: "error - copy without source", args: []string{"copy"}, wantErr: errVMCopyUsage},
		{
			name:          "error - build with no vm dir reads no secret",
			args:          []string{"build"},
			wantErrPrefix: "checking vm dir: ",
			setup: func(t *testing.T, configDir string) {
				t.Helper()

				require.NoError(t, os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte("version: 1\n"), 0o600))

				binDir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
				t.Setenv("PATH", binDir)
				t.Setenv("XENA_SECRETS_DIR", t.TempDir())

				t.Setenv("XENA_VM_DIR", filepath.Join(t.TempDir(), "missing"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			configDir := t.TempDir()
			t.Setenv("XENA_REPO_CONFIG_DIR", configDir)
			setAppConfig(t)

			answer := tt.vmIn
			if answer == "" {
				answer = "y\n"
			}
			vmIn = strings.NewReader(answer)
			t.Cleanup(func() { vmIn = os.Stdin })

			if tt.setup != nil {
				tt.setup(t, configDir)
			}
			logger := slog.New(slog.DiscardHandler)

			// when
			err := runVM(context.Background(), tt.args, logger)

			// then
			require.Error(t, err)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			if tt.wantErrPrefix != "" {
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
			}
		})
	}
}

func TestPrintVMRecipe(t *testing.T) {
	tests := []struct {
		name    string
		detail  string
		err     error
		want    string
		wantErr error
	}{
		{name: "happy path - up to date", detail: "up to date", want: "vm recipe: up to date\n"},
		{
			name:    "error - stale prints and fails",
			detail:  "update in place: claude",
			err:     vm.ErrStale,
			want:    "vm recipe: update in place: claude\n",
			wantErr: vm.ErrStale,
		},
		{name: "error - check fails", detail: "unknown", err: errFakeCheck, wantErr: errFakeCheck},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := printVMRecipe(&out, tt.detail, tt.err)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestNewDiskKeyStore(t *testing.T) {
	t.Run("happy path - reads the disk key from the token service", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		calls := filepath.Join(binDir, "calls")
		age := fmt.Sprintf("#!/bin/sh\necho age >> %q\nexit 1\n", calls)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte(age), 0o700))
		t.Setenv("PATH", binDir)
		t.Setenv("XENA_SECRETS_SOCKET", serveOneSecret(t, "ok 4\ndisk"))

		stderr := swapFile(t, &os.Stderr)

		store, err := newDiskKeyStore(slog.New(slog.DiscardHandler))
		require.NoError(t, err)

		// when
		got, err := store.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		assert.Equal(t, "disk", string(got))
		assert.NoFileExists(t, calls)

		gotStderr, err := os.ReadFile(stderr)
		require.NoError(t, err)
		assert.Empty(t, string(gotStderr))
	})

	t.Run("error - prints only the disk unlock touch line", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
		marker := filepath.Join(binDir, "notified")
		notifySend := fmt.Sprintf("#!/bin/sh\necho shown >> %q\n", marker)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(notifySend), 0o700))
		t.Setenv("PATH", binDir)

		secretsDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "secrets.age"), nil, 0o600))

		stdout := swapFile(t, &os.Stdout)
		stderr := swapFile(t, &os.Stderr)

		store, err := newDiskKeyStore(slog.New(slog.DiscardHandler))
		require.NoError(t, err)

		// when
		_, err = store.Get(context.Background(), "a")

		// then
		require.ErrorContains(t, err, "decrypting secret")

		gotStdout, err := os.ReadFile(stdout)
		require.NoError(t, err)
		assert.Empty(t, string(gotStdout))

		gotStderr, err := os.ReadFile(stderr)
		require.NoError(t, err)
		assert.Equal(t, "touch your YubiKey to unlock the VM disk\n", string(gotStderr))

		notified, err := os.ReadFile(marker)
		require.NoError(t, err)
		assert.Equal(t, "shown\n", string(notified))
	})

	t.Run("error - age missing", func(t *testing.T) {
		// given
		t.Setenv("PATH", t.TempDir())

		// when
		_, err := newDiskKeyStore(slog.New(slog.DiscardHandler))

		// then
		require.ErrorContains(t, err, "building secrets store")
	})
}

func TestNewBuildStore(t *testing.T) {
	t.Run("happy path - one decrypt serves every secret a build reads", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		calls := filepath.Join(binDir, "calls")
		age := fmt.Sprintf(
			"#!/bin/sh\necho \"$1\" >> %q\n"+
				"if [ \"$1\" = -d ]; then printf '{\"jira-bot-token\":\"dG9rZW4=\"}'; exit 0; fi\n"+
				"while read -r _; do :; done\nprintf encrypted\n",
			calls,
		)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte(age), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte("#!/bin/sh\n"), 0o700))
		t.Setenv("PATH", binDir)

		secretsDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "secrets.age"), nil, 0o600))

		stderr := swapFile(t, &os.Stderr)

		store, err := newBuildStore(slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		require.NoError(t, store.Load(context.Background(), vm.JiraBotEntry))
		t.Cleanup(store.Close)

		// when
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("disk-key")))
		key, err := store.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)
		token, err := store.Get(context.Background(), "jira-bot-token")
		require.NoError(t, err)

		// then
		assert.Equal(t, "disk-key", string(key))
		assert.Equal(t, "token", string(token))

		gotCalls, err := os.ReadFile(calls)
		require.NoError(t, err)
		assert.Equal(t, "-d\n-e\n", string(gotCalls))

		gotStderr, err := os.ReadFile(stderr)
		require.NoError(t, err)
		assert.Equal(t, "touch your YubiKey to unlock your secrets for the build\n", string(gotStderr))
	})

	t.Run("error - jira token missing", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
		t.Setenv("PATH", binDir)
		t.Setenv("XENA_SECRETS_DIR", t.TempDir())

		store, err := newBuildStore(slog.New(slog.DiscardHandler))
		require.NoError(t, err)

		// when
		err = store.Load(context.Background(), vm.JiraBotEntry)

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)
		require.True(t, strings.HasPrefix(err.Error(), "preloading secrets: "), err.Error())
	})
}

func serveOneSecret(t *testing.T, reply string) string {
	t.Helper()

	dir, err := os.MkdirTemp("", "vm-secrets")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	path := filepath.Join(dir, "secrets.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = io.WriteString(conn, reply)
	}()

	return path
}

func swapFile(t *testing.T, target **os.File) string {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "out")
	require.NoError(t, err)

	original := *target
	*target = file
	t.Cleanup(func() {
		*target = original
		_ = file.Close()
	})

	return file.Name()
}
