package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsRepoName(t *testing.T) {
	tests := []struct {
		name string
		repo string
		want bool
	}{
		{name: "happy path - repo", repo: "tahardi/xena", want: true},
		{name: "happy path - dots and capitals", repo: "tahardi/My.Repo_2", want: true},
		{name: "error - other owner", repo: "other/repo"},
		{name: "error - dot path", repo: "tahardi/.."},
		{name: "error - parent path", repo: "../evil"},
		{name: "error - nested path", repo: "tahardi/x/y"},
		{name: "error - url", repo: "https://example.com/x"},
		{name: "error - no name", repo: "tahardi/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			repo := tt.repo

			// when
			got := IsRepoName(repo)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestAgent_cloneRepo(t *testing.T) {
	t.Run("happy path - clones a missing repo", func(t *testing.T) {
		// given
		h := newHarness(t, "")
		dest := filepath.Join(h.agent.home, "Documents", "code", "xena")

		// when
		err := h.agent.cloneRepo(context.Background(), "tahardi/xena")

		// then
		require.NoError(t, err)
		require.DirExists(t, dest)

		calls, err := os.ReadFile(filepath.Join(h.tmp, "git-calls"))
		require.NoError(t, err)
		require.Equal(t, "clone -- https://github.com/tahardi/xena "+dest+"\n", string(calls))
	})

	t.Run("happy path - skips a repo already there", func(t *testing.T) {
		// given
		h := newHarness(t, "")
		require.NoError(t, os.MkdirAll(filepath.Join(h.agent.home, "Documents", "code", "xena"), 0o700))

		// when
		err := h.agent.cloneRepo(context.Background(), "tahardi/xena")

		// then
		require.NoError(t, err)
		require.NoFileExists(t, filepath.Join(h.tmp, "git-calls"))
	})

	t.Run("error - clone fails", func(t *testing.T) {
		// given
		h := newHarness(t, "")
		writeScript(t, h.agent.git, "exit 128\n")

		// when
		err := h.agent.cloneRepo(context.Background(), "tahardi/xena")

		// then
		require.ErrorContains(t, err, "cloning tahardi/xena: ")
	})
}
