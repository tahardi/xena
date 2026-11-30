package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		vm         string
		wantErr    error
		wantErrMsg string
		wantStdout string
	}{
		{
			name:       "unknown flag",
			args:       []string{"--bogus"},
			wantErrMsg: "parsing flags",
			wantStdout: "Usage of xena-prompt",
		},
		{
			name:       "missing vm config",
			wantErrMsg: "loading vm config",
		},
		{
			name: "zero prompt timeout",
			vm: `version: 1
prompt_timeout_seconds: 0
`,
			wantErr:    errInvalidPromptTimeout,
			wantErrMsg: "checking prompt timeout",
		},
		{
			name: "negative prompt timeout",
			vm: `version: 1
prompt_timeout_seconds: -1
`,
			wantErr:    errInvalidPromptTimeout,
			wantErrMsg: "checking prompt timeout",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			configDir := t.TempDir()
			t.Setenv("XENA_REPO_CONFIG_DIR", configDir)
			t.Setenv("XENA_WATCH_STATE_DIR", t.TempDir())
			t.Setenv("XENA_PROMPT_SOCKET", filepath.Join(t.TempDir(), "prompt.sock"))

			if tt.vm != "" {
				require.NoError(t, os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(tt.vm), 0o600))
			}

			stdout := tempStdout(t)

			// when
			err := run(t.Context(), tt.args, slog.New(slog.DiscardHandler))

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}

			require.ErrorContains(t, err, tt.wantErrMsg)

			got, readErr := os.ReadFile(stdout)
			require.NoError(t, readErr)

			if tt.wantStdout == "" {
				assert.Empty(t, string(got))

				return
			}

			assert.Contains(t, string(got), tt.wantStdout)
		})
	}

	t.Run("happy path - help prints usage", func(t *testing.T) {
		// given
		stdout := tempStdout(t)

		// when
		err := run(t.Context(), []string{"--help"}, slog.New(slog.DiscardHandler))

		// then
		require.NoError(t, err)

		got, readErr := os.ReadFile(stdout)
		require.NoError(t, readErr)
		assert.Contains(t, string(got), "Usage of xena-prompt")
	})
}

func TestNewTouchCheckStore(t *testing.T) {
	t.Run("error - prints no read secret line", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
		t.Setenv("PATH", binDir)

		secretsDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "touch-check.age"), nil, 0o600))

		stdout := tempStdout(t)

		stdin, err := os.Open(filepath.Join(secretsDir, "touch-check.age"))
		require.NoError(t, err)

		original := os.Stdin
		os.Stdin = stdin
		t.Cleanup(func() {
			os.Stdin = original
			_ = stdin.Close()
		})

		store, err := newTouchCheckStore()
		require.NoError(t, err)
		assert.True(t, store.KillGroup)

		// when
		_, err = store.Get(t.Context(), "touch-check")

		// then
		require.ErrorContains(t, err, "decrypting secret")

		got, readErr := os.ReadFile(stdout)
		require.NoError(t, readErr)
		assert.Empty(t, string(got))
	})

	t.Run("error - age missing", func(t *testing.T) {
		// given
		t.Setenv("PATH", t.TempDir())

		// when
		_, err := newTouchCheckStore()

		// then
		require.ErrorContains(t, err, "building secrets store")
	})
}

func TestUseTerminal(t *testing.T) {
	tests := []struct {
		name       string
		terminal   func(t *testing.T) string
		wantSwitch bool
	}{
		{
			name: "happy path - sends output to the terminal",
			terminal: func(t *testing.T) string {
				t.Helper()

				path := filepath.Join(t.TempDir(), "tty")
				require.NoError(t, os.WriteFile(path, nil, 0o600))

				return path
			},
			wantSwitch: true,
		},
		{
			name: "happy path - keeps output without a terminal",
			terminal: func(t *testing.T) string {
				t.Helper()

				return filepath.Join(t.TempDir(), "missing")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			stdout, stderr := os.Stdout, os.Stderr
			t.Cleanup(func() {
				os.Stdout, os.Stderr = stdout, stderr
			})

			path := tt.terminal(t)

			// when
			useTerminal(path)

			// then
			if tt.wantSwitch {
				assert.Equal(t, path, os.Stdout.Name())
				assert.Equal(t, path, os.Stderr.Name())

				return
			}

			assert.Same(t, stdout, os.Stdout)
			assert.Same(t, stderr, os.Stderr)
		})
	}
}

func tempStdout(t *testing.T) string {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)

	stdout := os.Stdout
	os.Stdout = file
	t.Cleanup(func() {
		os.Stdout = stdout
		_ = file.Close()
	})

	return file.Name()
}
