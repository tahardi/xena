package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
)

func TestTokendClient(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "happy path - github api", url: githubAPI},
		{name: "happy path - other host", url: "https://example.com/path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			socket := filepath.Join(t.TempDir(), "missing.sock")
			t.Setenv("XENA_TOKEND_SOCKET", socket)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tt.url, nil)
			require.NoError(t, err)

			// when
			client := tokendClient()

			// then
			require.Equal(t, httpTimeout, client.Timeout)

			transport, ok := client.Transport.(*http.Transport)
			require.True(t, ok)
			require.NotNil(t, transport.DialContext)

			got, err := transport.Proxy(req)
			require.NoError(t, err)
			require.Equal(t, "http://"+proxyHost, got.String())

			_, err = transport.DialContext(t.Context(), "tcp", "example.com:443")
			require.ErrorContains(t, err, "dial unix "+socket)
		})
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		appConfig     string
		wantErrPrefix string
		wantStdout    string
	}{
		{
			name:          "error - unknown flag",
			args:          []string{"--bogus"},
			wantErrPrefix: "parsing flags",
			wantStdout:    "Usage of xena-tokend",
		},
		{name: "error - missing app config", args: nil, wantErrPrefix: "loading github app config"},
		{
			name:          "error - missing vm config",
			args:          nil,
			appConfig:     "version: 1\napp_id: 12345\ninstallation_id: 67890\n",
			wantErrPrefix: "loading vm config",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			configDir := t.TempDir()
			t.Setenv("XENA_CONFIG_DIR", configDir)
			t.Setenv("XENA_REPO_CONFIG_DIR", t.TempDir())

			if tt.appConfig != "" {
				path := filepath.Join(configDir, "github-app.yaml")
				require.NoError(t, os.WriteFile(path, []byte(tt.appConfig), 0o600))
			}

			stdout := tempStdout(t)
			logger := slog.New(slog.DiscardHandler)

			// when
			err := run(context.Background(), tt.args, logger, nil)

			// then
			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())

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
		logger := slog.New(slog.DiscardHandler)

		// when
		err := run(context.Background(), []string{"--help"}, logger, nil)

		// then
		require.NoError(t, err)

		got, readErr := os.ReadFile(stdout)
		require.NoError(t, readErr)
		assert.Contains(t, string(got), "Usage of xena-tokend")
	})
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

func TestUnlock(t *testing.T) {
	t.Run("error - prints no touch prompt when age is missing", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		marker := filepath.Join(binDir, "notified")
		script := fmt.Sprintf("#!/bin/sh\n: > %q\n", marker)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(script), 0o700))
		t.Setenv("PATH", binDir)

		var buf bytes.Buffer

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, &buf, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "building secrets store"), err.Error())
		assert.Empty(t, buf.String())
		assert.NoFileExists(t, marker)
	})

	t.Run("error - prints touch prompt before decrypting", func(t *testing.T) {
		// given
		fakeAge(t, t.TempDir())

		var buf bytes.Buffer

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, &buf, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "reading secret"), err.Error())
		assert.Equal(t, "touch your YubiKey to unlock the GitHub token service\n", buf.String())
	})

	t.Run("error - prints no second touch prompt", func(t *testing.T) {
		// given
		fakeAge(t, t.TempDir())
		secretsDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, appKeyName+".age"), nil, 0o600))

		stdout, err := os.CreateTemp(t.TempDir(), "stdout")
		require.NoError(t, err)

		original := os.Stdout
		os.Stdout = stdout
		t.Cleanup(func() {
			os.Stdout = original
			_ = stdout.Close()
		})

		// when
		_, err = unlock(context.Background(), github.AppConfig{}, io.Discard, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "decrypting secret"), err.Error())

		printed, err := os.ReadFile(stdout.Name())
		require.NoError(t, err)
		assert.Empty(t, string(printed))
	})

	t.Run("error - prints touch prompt before notify-send", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		fakeAge(t, binDir)
		marker := filepath.Join(binDir, "notified")
		script := fmt.Sprintf("#!/bin/sh\n: > %q\n", marker)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(script), 0o700))

		var statErr error
		out := writerFunc(func(p []byte) (int, error) {
			_, statErr = os.Stat(marker)

			return len(p), nil
		})

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, out, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "reading secret"), err.Error())
		require.ErrorIs(t, statErr, os.ErrNotExist)
		require.FileExists(t, marker)
	})

	t.Run("error - touch notification is normal urgency", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		fakeAge(t, binDir)
		argsFile := filepath.Join(binDir, "args")
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %q\n", argsFile)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(script), 0o700))

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, io.Discard, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "reading secret"), err.Error())

		args, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		want := "--app-name=Xena\n--urgency=normal\nTouch your YubiKey\nto unlock the GitHub token service\n"
		assert.Equal(t, want, string(args))
	})

	t.Run("error - logs when notify-send fails", func(t *testing.T) {
		// given
		fakeAge(t, t.TempDir())

		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, nil))

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, io.Discard, logger)

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "reading secret"), err.Error())
		assert.Contains(t, logs.String(), `"level":"WARN"`)
		assert.Contains(t, logs.String(), `"msg":"sending desktop notification"`)
		assert.Contains(t, logs.String(), `"error":`)
	})

	t.Run("error - continues when the prompt write fails", func(t *testing.T) {
		// given
		fakeAge(t, t.TempDir())

		out := writerFunc(func([]byte) (int, error) {
			return 0, os.ErrClosed
		})

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, out, slog.New(slog.DiscardHandler))

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "reading secret"), err.Error())
	})
}

func TestNotifyLocked(t *testing.T) {
	t.Run("happy path - critical notification names the restart command", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		t.Setenv("PATH", binDir)
		argsFile := filepath.Join(binDir, "args")
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %q\n", argsFile)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(script), 0o700))

		// when
		notifyLocked(context.Background(), slog.New(slog.DiscardHandler))

		// then
		args, err := os.ReadFile(argsFile)
		require.NoError(t, err)

		lines := strings.Split(strings.TrimSuffix(string(args), "\n"), "\n")
		require.Len(t, lines, 4)
		assert.Equal(t, "--app-name=Xena", lines[0])
		assert.Equal(t, "--urgency=critical", lines[1])
		assert.Equal(t, lockedTitle, lines[2])
		assert.Contains(t, lines[3], "systemctl --user restart xena-tokend.service")
	})

	t.Run("error - logs when notify-send fails", func(t *testing.T) {
		// given
		t.Setenv("PATH", t.TempDir())

		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, nil))

		// when
		notifyLocked(context.Background(), logger)

		// then
		assert.Contains(t, logs.String(), `"level":"WARN"`)
		assert.Contains(t, logs.String(), `"msg":"sending locked notification"`)
		assert.Contains(t, logs.String(), `"error":`)
	})
}

func fakeAge(t *testing.T, binDir string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
	t.Setenv("PATH", binDir)
	t.Setenv("XENA_SECRETS_DIR", t.TempDir())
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

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) {
	return f(p)
}
