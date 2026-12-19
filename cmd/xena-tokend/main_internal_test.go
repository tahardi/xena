package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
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

var errMadeUp = errors.New("made-up keyring failure")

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

type fakeKeys struct {
	value []byte
	err   error
	asked string
}

func (f *fakeKeys) Get(_ context.Context, name string) ([]byte, error) {
	f.asked = name

	return f.value, f.err
}

func TestUnlock(t *testing.T) {
	t.Run("happy path - reads the app key through the keyring", func(t *testing.T) {
		// given
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)

		pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		keys := &fakeKeys{value: pemKey}

		// when
		app, err := unlock(context.Background(), github.AppConfig{AppID: 12345}, keys)

		// then
		require.NoError(t, err)
		assert.Equal(t, appKeyName, keys.asked)
		assert.Equal(t, int64(12345), app.ID)
		assert.True(t, key.Equal(app.Key))
	})

	t.Run("error - the keyring refuses", func(t *testing.T) {
		// given
		keys := &fakeKeys{err: errMadeUp}

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, keys)

		// then
		require.ErrorIs(t, err, errMadeUp)
	})

	t.Run("error - the app key is not a key", func(t *testing.T) {
		// given
		keys := &fakeKeys{value: []byte("made-up")}

		// when
		_, err := unlock(context.Background(), github.AppConfig{}, keys)

		// then
		require.ErrorIs(t, err, github.ErrInvalidKey)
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
