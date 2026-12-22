package main

import (
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "anchorhold")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return bin
}

func captureStdout(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "stdout")
	file, err := os.Create(path)
	require.NoError(t, err)

	saved := os.Stdout
	os.Stdout = file
	t.Cleanup(func() {
		os.Stdout = saved
		file.Close()
	})
	return path
}

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantOut string
		wantErr string
	}{
		{name: "happy path - help", args: []string{"-h"}, wantOut: "-snapshots"},
		{name: "happy path - snapshots flag", args: []string{"-snapshots", t.TempDir(), "-h"}},
		{name: "happy path - help names the budget flags", args: []string{"-h"}, wantOut: "-daily-bytes"},
		{
			name: "happy path - budget flags",
			args: []string{"-budget", filepath.Join(t.TempDir(), "vault-budget.json"), "-daily-bytes", "1024", "-h"},
		},
		{name: "happy path - help names the vault flag", args: []string{"-h"}, wantOut: "-vault string"},
		{
			name: "error - vault flag names a missing vault",
			args: []string{"-vault", "infra", "-anchorhold", writeScript(
				t,
				`echo '{"vaults":[{"name":"tech","path":"/nonexistent/tech","shared":true}]}'`,
			)},
			wantErr: "no vault named infra",
		},
		{name: "error - unknown flag", args: []string{"-bogus"}, wantErr: "parsing flags"},
		{
			name:    "error - anchorhold fails",
			args:    []string{"-anchorhold", writeScript(t, "exit 2")},
			wantErr: "reading vault root",
		},
		{
			name: "error - vault root missing",
			args: []string{"-anchorhold", writeScript(
				t,
				`echo '{"vaults":[{"name":"tech","path":"/nonexistent/tech","shared":true}]}'`,
			)},
			wantErr: "resolving vault root",
		},
		{
			name: "error - no recall threshold",
			args: []string{"-anchorhold", writeScript(
				t,
				`echo '{"vaults":[{"name":"tech","path":"`+t.TempDir()+`","shared":true}],"recall":{}}'`,
			)},
			wantErr: "reading recall threshold",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			t.Setenv("HOME", t.TempDir())
			logger := slog.New(slog.DiscardHandler)
			out := captureStdout(t)

			// when
			err := run(t.Context(), tt.args, logger)

			// then
			printed, readErr := os.ReadFile(out)
			require.NoError(t, readErr)
			require.Contains(t, string(printed), tt.wantOut)

			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestListen(t *testing.T) {
	t.Run("error - non-socket at socket path", func(t *testing.T) {
		// given
		socket := filepath.Join(t.TempDir(), "vault.sock")
		require.NoError(t, os.WriteFile(socket, []byte("keep"), 0o600))

		// when
		_, err := listen(t.Context(), socket)

		// then
		require.ErrorIs(t, err, errNonSocket)
		data, readErr := os.ReadFile(socket)
		require.NoError(t, readErr)
		require.Equal(t, "keep", string(data))
	})

	t.Run("happy path - creates state dir and socket", func(t *testing.T) {
		// given
		socket := filepath.Join(t.TempDir(), "state", "vault.sock")

		// when
		ln, err := listen(t.Context(), socket)

		// then
		require.NoError(t, err)
		defer ln.Close()

		dir, err := os.Stat(filepath.Dir(socket))
		require.NoError(t, err)
		require.Equal(t, fs.FileMode(0o700), dir.Mode().Perm())

		info, err := os.Lstat(socket)
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&fs.ModeSocket)
		require.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	})

	t.Run("happy path - replaces stale socket", func(t *testing.T) {
		// given
		socket := filepath.Join(t.TempDir(), "vault.sock")
		var lc net.ListenConfig
		stale, err := lc.Listen(t.Context(), "unix", socket)
		require.NoError(t, err)

		unixStale, ok := stale.(*net.UnixListener)
		require.True(t, ok)
		unixStale.SetUnlinkOnClose(false)
		require.NoError(t, stale.Close())

		// when
		ln, err := listen(t.Context(), socket)

		// then
		require.NoError(t, err)
		defer ln.Close()

		var dialer net.Dialer
		conn, err := dialer.DialContext(t.Context(), "unix", socket)
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	})
}
