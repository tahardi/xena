package main

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/health"
)

func TestRunHealth(t *testing.T) {
	ok := health.Check{Name: "xena-proxy", Run: func(context.Context) (string, error) { return "active", nil }}
	bad := health.Check{
		Name: "vm-image",
		Run:  func(context.Context) (string, error) { return "rebuild due", health.ErrNotOK },
	}

	tests := []struct {
		name    string
		checks  []health.Check
		want    string
		wantErr error
	}{
		{
			name:   "happy path - all ok",
			checks: []health.Check{ok},
			want:   "xena-proxy  ok  active\n",
		},
		{
			name:    "error - one check fails",
			checks:  []health.Check{ok, bad},
			want:    "xena-proxy  ok    active\nvm-image    FAIL  rebuild due\n",
			wantErr: errChecksFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := runHealth(context.Background(), &out, tt.checks)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestDefaultChecks(t *testing.T) {
	tests := []struct {
		name   string
		config bool
		want   bool
	}{
		{name: "happy path - adds vm-recipe with a vm config", config: true, want: true},
		{name: "happy path - no vm-recipe without a vm config"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			configDir := t.TempDir()
			if tt.config {
				configDir = "../../config"
			}
			t.Setenv("XENA_REPO_CONFIG_DIR", configDir)
			setAppConfig(t)

			// when
			checks := defaultChecks(slog.New(slog.DiscardHandler))

			// then
			names := make([]string, 0, len(checks))
			for _, c := range checks {
				names = append(names, c.Name)
			}

			if tt.want {
				assert.Equal(t, "vm-recipe", names[len(names)-1])
				return
			}

			assert.NotContains(t, names, "vm-recipe")
		})
	}
	t.Run("happy path - no vm-recipe without an app config", func(t *testing.T) {
		// given
		t.Setenv("XENA_REPO_CONFIG_DIR", "../../config")
		t.Setenv("XENA_CONFIG_DIR", t.TempDir())
		t.Setenv("PATH", t.TempDir())

		// when
		checks := defaultChecks(slog.New(slog.DiscardHandler))

		// then
		var vmCheck health.Check
		names := make([]string, 0, len(checks))
		for _, c := range checks {
			names = append(names, c.Name)
			if c.Name == "vm" {
				vmCheck = c
			}
		}

		assert.NotContains(t, names, "vm-recipe")
		require.NotNil(t, vmCheck.Run)

		detail, _ := vmCheck.Run(context.Background())
		assert.NotEqual(t, "no vm config", detail)
	})
}
