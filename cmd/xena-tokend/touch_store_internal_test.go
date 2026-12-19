package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTouchStore_All(t *testing.T) {
	t.Run("happy path - announces the touch, then decrypts", func(t *testing.T) {
		// given
		binDir := t.TempDir()
		marker := filepath.Join(binDir, "notified")
		notifySend := fmt.Sprintf("#!/bin/sh\necho \"$*\" > %q\n", marker)
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "notify-send"), []byte(notifySend), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "age"), []byte("#!/bin/sh\nprintf '{\"vm-disk-key\":\"ZGlzaw==\"}'\n"), 0o700))
		t.Setenv("PATH", binDir)

		secretsDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "secrets.age"), nil, 0o600))

		var out bytes.Buffer
		store, err := newTouchStore(&out, slog.New(slog.DiscardHandler))
		require.NoError(t, err)

		// when
		got, err := store.All(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, map[string][]byte{"vm-disk-key": []byte("disk")}, got)
		assert.Equal(t, "touch your YubiKey to unlock your secrets for the next four hours\n", out.String())

		notified, err := os.ReadFile(marker)
		require.NoError(t, err)
		assert.Contains(t, string(notified), "to unlock your secrets for the next four hours")
		assert.Contains(t, string(notified), "critical")
	})

	t.Run("error - age missing", func(t *testing.T) {
		// given
		t.Setenv("PATH", t.TempDir())

		// when
		_, err := newTouchStore(&bytes.Buffer{}, slog.New(slog.DiscardHandler))

		// then
		require.ErrorContains(t, err, "building secrets store")
	})
}
