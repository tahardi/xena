package agent

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgent_claudeVersion(t *testing.T) {
	t.Run("happy path - prints the version", func(t *testing.T) {
		// given
		h := newHarness(t, "")

		// when
		err := h.agent.claudeVersion(context.Background())

		// then
		require.NoError(t, err)
		require.Equal(t, "2.1.0 (Claude Code)\n", h.stdout.String())
	})

	t.Run("error - claude fails", func(t *testing.T) {
		// given
		h := newHarness(t, "")
		writeScript(t, h.agent.claude, "exit 1\n")

		// when
		err := h.agent.claudeVersion(context.Background())

		// then
		require.ErrorContains(t, err, "reading claude code version: ")
	})
}

func TestAgent_checkHooks(t *testing.T) {
	tests := []struct {
		name       string
		settings   string
		wantErr    error
		wantPrefix string
	}{
		{name: "happy path - all hooks", settings: allHooks},
		{
			name:       "error - missing hook",
			settings:   `{"hooks": {"Notification": [], "SessionStart": [], "Stop": [], "UserPromptSubmit": []}}`,
			wantErr:    ErrMissingHook,
			wantPrefix: "checking managed settings hooks: ",
		},
		{
			name:       "error - no hooks",
			settings:   `{}`,
			wantErr:    ErrMissingHook,
			wantPrefix: "checking managed settings hooks: ",
		},
		{name: "error - not json", settings: "nope", wantPrefix: "parsing managed settings: "},
		{name: "error - no settings file", wantPrefix: "reading managed settings: "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, "")
			if tt.settings != "" {
				writeFile(t, h.agent.settings, tt.settings)
			}

			// when
			err := h.agent.checkHooks()

			// then
			if tt.wantPrefix == "" {
				require.NoError(t, err)
				return
			}

			require.ErrorContains(t, err, tt.wantPrefix)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}

func TestAgent_loginReady(t *testing.T) {
	tests := []struct {
		name    string
		content *string
		wantErr error
	}{
		{name: "happy path - credentials present", content: new("{}")},
		{name: "error - credentials empty", content: new(""), wantErr: ErrEmptyFile},
		{name: "error - no credentials", wantErr: ErrEmptyFile},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t, "")
			if tt.content != nil {
				writeFile(t, filepath.Join(h.agent.home, ".claude", ".credentials.json"), *tt.content)
			}

			// when
			err := h.agent.loginReady()

			// then
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
