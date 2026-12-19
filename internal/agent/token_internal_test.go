package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgent_clearToken(t *testing.T) {
	tests := []struct {
		name     string
		existing bool
	}{
		{name: "happy path - removes the token", existing: true},
		{name: "happy path - no token", existing: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, "")
			path := filepath.Join(h.agent.home, ".config", "xena", "github-token")

			if tt.existing {
				writeFile(t, path, "tok-fake-1")
			}

			// when
			err := h.agent.clearToken()

			// then
			require.NoError(t, err)
			require.NoFileExists(t, path)
		})
	}
}

func TestAgent_tokenReady(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, path string)
		wantErr error
	}{
		{
			name:  "happy path - token present",
			setup: func(t *testing.T, path string) { t.Helper(); writeFile(t, path, "tok-fake-1") },
		},
		{
			name:    "error - token empty",
			setup:   func(t *testing.T, path string) { t.Helper(); writeFile(t, path, "") },
			wantErr: ErrEmptyFile,
		},
		{
			name:    "error - token is a folder",
			setup:   func(t *testing.T, path string) { t.Helper(); require.NoError(t, os.MkdirAll(path, 0o700)) },
			wantErr: ErrEmptyFile,
		},
		{name: "error - no token", setup: func(*testing.T, string) {}, wantErr: ErrEmptyFile},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, "")
			tt.setup(t, filepath.Join(h.agent.home, ".config", "xena", "github-token"))

			// when
			err := h.agent.tokenReady()

			// then
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
