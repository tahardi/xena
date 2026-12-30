package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
)

const (
	testVMConfig  = "version: 1\nname: xena-dev\n"
	testAppConfig = "version: 1\napp_id: 1\ninstallation_id: 2\nrepos:\n  - maple\n  - xena\n"
)

func setAppConfig(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XENA_CONFIG_DIR", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "github-app.yaml"), []byte(testAppConfig), 0o640))
}

func TestAppRepos(t *testing.T) {
	tests := []struct {
		name  string
		repos []string
		want  []string
	}{
		{
			name:  "happy path - names become tahardi repos in order",
			repos: []string{"maple", "xena"},
			want:  []string{"tahardi/maple", "tahardi/xena"},
		},
		{
			name:  "happy path - no repos",
			repos: nil,
			want:  []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			app := github.AppConfig{Repos: tt.repos}

			// when
			got := appRepos(app)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestLoadVMConfig(t *testing.T) {
	tests := []struct {
		name      string
		vmFile    string
		appFile   string
		want      []string
		wantError string
	}{
		{
			name:    "happy path - repos come from the app config",
			vmFile:  testVMConfig,
			appFile: testAppConfig,
			want:    []string{"tahardi/maple", "tahardi/xena"},
		},
		{
			name:      "error - no app config",
			vmFile:    testVMConfig,
			wantError: "loading github app config",
		},
		{
			name:      "error - no vm config",
			appFile:   testAppConfig,
			wantError: "loading vm config",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			repoDir := t.TempDir()
			configDir := t.TempDir()
			t.Setenv("XENA_REPO_CONFIG_DIR", repoDir)
			t.Setenv("XENA_CONFIG_DIR", configDir)

			if tt.vmFile != "" {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "vm.yaml"), []byte(tt.vmFile), 0o640))
			}

			if tt.appFile != "" {
				require.NoError(t, os.WriteFile(filepath.Join(configDir, "github-app.yaml"), []byte(tt.appFile), 0o640))
			}

			// when
			got, err := loadVMConfig()

			// then
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
				return
			}

			require.NoError(t, err)
			require.Equal(t, "xena-dev", got.Name)
			require.Equal(t, tt.want, got.Repos)
		})
	}
}
