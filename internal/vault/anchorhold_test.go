package vault_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vault"
)

const fakeAnchorhold = `#!/bin/sh
dir=$(dirname "$0")
printf '%s\n' "$@" > "$dir/args"
cat > "$dir/stdin"
printf '%s' "$FAKE_OUT"
exit "${FAKE_EXIT:-0}"
`

func newFakeAnchorhold(t *testing.T, out string, exit string) (vault.Anchorhold, string) {
	t.Helper()

	dir := t.TempDir()
	bin := filepath.Join(dir, "anchorhold")
	require.NoError(t, os.WriteFile(bin, []byte(fakeAnchorhold), 0o700))

	t.Setenv("FAKE_OUT", out)
	t.Setenv("FAKE_EXIT", exit)
	return vault.Anchorhold{Bin: bin, Vault: "tech"}, dir
}

func readFakeArgs(t *testing.T, dir string) []string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, "args"))
	require.NoError(t, err)
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func readFakeStdin(t *testing.T, dir string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, "stdin"))
	require.NoError(t, err)
	return string(data)
}

func TestAnchorhold_Search(t *testing.T) {
	t.Run("happy path - decodes results", func(t *testing.T) {
		// given
		out := `[{"path":"Projects/a.md","title":"A","heading":"H","score":1.5,"snippet":"s",` +
			`"token_estimate":3,"tags":[],"matched_by":"keyword"},` +
			`{"path":"Ideas.md","title":"Ideas","heading":"","score":1,"snippet":"t"}]`
		notes, dir := newFakeAnchorhold(t, out, "0")

		// when
		got, err := notes.Search(t.Context(), "-q", 7)

		// then
		require.NoError(t, err)
		require.Equal(t, []string{"search", "--json", "-n", "7", "--vault", "tech", "--", "-q"}, readFakeArgs(t, dir))
		require.Equal(t, []vault.SearchResult{
			{Path: "Projects/a.md", Title: "A", Heading: "H", Snippet: "s", Tags: []string{}},
			{Path: "Ideas.md", Title: "Ideas", Snippet: "t"},
		}, got)
	})

	t.Run("happy path - semantic search", func(t *testing.T) {
		// given
		out := `[{"path":"Learning/a.md","heading":"H","similarity":0.61,"snippet":"s"}]`
		notes, dir := newFakeAnchorhold(t, out, "0")

		// when
		got, err := notes.Semantic(t.Context(), "q", 3)

		// then
		require.NoError(t, err)
		require.Equal(
			t,
			[]string{"search", "--json", "-n", "3", "--semantic", "--chunks", "--vault", "tech", "--", "q"},
			readFakeArgs(t, dir),
		)
		require.Equal(t, []vault.SearchResult{
			{Path: "Learning/a.md", Heading: "H", Snippet: "s", Similarity: new(0.61)},
		}, got)
	})

	t.Run("error - semantic search non-zero exit", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "secret stdout", "2")

		// when
		_, err := notes.Semantic(t.Context(), "q", 3)

		// then
		require.True(t, strings.HasPrefix(err.Error(), "searching notes"))
		require.NotContains(t, err.Error(), "secret stdout")
	})

	t.Run("error - bad json", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "not json secret", "0")

		// when
		_, err := notes.Search(t.Context(), "q", 7)

		// then
		require.True(t, strings.HasPrefix(err.Error(), "searching notes"))
		require.NotContains(t, err.Error(), "secret")
	})

	t.Run("error - non-zero exit", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "secret stdout", "2")

		// when
		_, err := notes.Search(t.Context(), "q", 7)

		// then
		require.True(t, strings.HasPrefix(err.Error(), "searching notes"))
		require.NotContains(t, err.Error(), "secret stdout")
	})
}

func TestAnchorhold_Get(t *testing.T) {
	t.Run("happy path - decodes note", func(t *testing.T) {
		// given
		out := `{"path":"Projects/a.md","title":"A","tags":["x"],"sections":[{"heading":"H","text":"body"}]}`
		notes, dir := newFakeAnchorhold(t, out, "0")

		// when
		got, err := notes.Get(t.Context(), "Projects/a.md")

		// then
		require.NoError(t, err)
		require.Equal(t, []string{"get", "--json", "--vault", "tech", "--", "Projects/a.md"}, readFakeArgs(t, dir))
		require.Equal(t, vault.Note{
			Path:     "Projects/a.md",
			Title:    "A",
			Tags:     []string{"x"},
			Sections: []vault.Section{{Heading: "H", Text: "body"}},
		}, got)
	})

	t.Run("error - not found", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "", "1")

		// when
		_, err := notes.Get(t.Context(), "Projects/a.md")

		// then
		require.ErrorIs(t, err, vault.ErrNoteNotFound)
	})

	t.Run("error - bad json", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "not json secret", "0")

		// when
		_, err := notes.Get(t.Context(), "Projects/a.md")

		// then
		require.True(t, strings.HasPrefix(err.Error(), "getting note"))
		require.NotContains(t, err.Error(), "secret")
	})

	t.Run("error - other exit", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "", "2")

		// when
		_, err := notes.Get(t.Context(), "Projects/a.md")

		// then
		require.NotErrorIs(t, err, vault.ErrNoteNotFound)
		require.True(t, strings.HasPrefix(err.Error(), "getting note"))
	})
}

func TestAnchorhold_Write(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		exit     string
		wantArgs []string
		wantErr  string
	}{
		{
			name:     "happy path - create",
			mode:     "create",
			exit:     "0",
			wantArgs: []string{"write", "--vault", "tech", "--no-index", "--", "Projects/a.md"},
		},
		{
			name:     "happy path - overwrite",
			mode:     "overwrite",
			exit:     "0",
			wantArgs: []string{"write", "--overwrite", "--vault", "tech", "--no-index", "--", "Projects/a.md"},
		},
		{name: "error - append", mode: "append", exit: "0", wantErr: "writing note: unknown mode"},
		{name: "error - non-zero exit", mode: "create", exit: "2", wantErr: "writing note"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			notes, dir := newFakeAnchorhold(t, "", tt.exit)
			content := "---\nsource: xena-vm\n---\nmade-up body\n"

			// when
			err := notes.Write(t.Context(), "Projects/a.md", content, tt.mode)

			// then
			if tt.wantErr != "" {
				require.Error(t, err)
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErr), err.Error())
				require.NotContains(t, err.Error(), "made-up body")
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.wantArgs, readFakeArgs(t, dir))
			require.Equal(t, content, readFakeStdin(t, dir))
		})
	}
}

func TestAnchorhold_Root(t *testing.T) {
	const vaults = `{"vaults":[{"name":"personal","path":"~/p","shared":false},` +
		`{"name":"tech","path":"~/t","shared":true}]}`

	t.Run("happy path - named shared vault", func(t *testing.T) {
		// given
		home := t.TempDir()
		t.Setenv("HOME", home)
		notes, dir := newFakeAnchorhold(t, vaults, "0")

		// when
		got, err := notes.Root(t.Context())

		// then
		require.NoError(t, err)
		require.Equal(t, []string{"config", "show", "--json"}, readFakeArgs(t, dir))
		require.Equal(t, filepath.Join(home, "t"), got)
	})

	kept := []struct {
		name string
		path string
	}{
		{name: "happy path - absolute vault path kept", path: "/srv/t"},
		{name: "happy path - other user's home path kept", path: "~other/t"},
	}
	for _, tt := range kept {
		t.Run(tt.name, func(t *testing.T) {
			// given
			t.Setenv("HOME", t.TempDir())
			notes, _ := newFakeAnchorhold(t, `{"vaults":[{"name":"tech","path":"`+tt.path+`","shared":true}]}`, "0")

			// when
			got, err := notes.Root(t.Context())

			// then
			require.NoError(t, err)
			require.Equal(t, tt.path, got)
		})
	}

	rootErrors := []struct {
		name  string
		out   string
		exit  string
		vault string
		want  string
	}{
		{name: "error - bad json", out: "not json secret", exit: "0", vault: "tech"},
		{name: "error - non-zero exit", out: vaults, exit: "2", vault: "tech"},
		{
			name:  "error - no vault named",
			out:   vaults,
			exit:  "0",
			vault: "infra",
			want:  "reading vault root: no vault named infra",
		},
		{
			name:  "error - vault is not shared",
			out:   vaults,
			exit:  "0",
			vault: "personal",
			want:  "reading vault root: vault is not shared",
		},
	}
	for _, tt := range rootErrors {
		t.Run(tt.name, func(t *testing.T) {
			// given
			notes, _ := newFakeAnchorhold(t, tt.out, tt.exit)
			notes.Vault = tt.vault

			// when
			_, err := notes.Root(t.Context())

			// then
			require.Error(t, err)
			require.True(t, strings.HasPrefix(err.Error(), "reading vault root"), err.Error())
			require.NotContains(t, err.Error(), "secret")

			if tt.want != "" {
				require.True(t, strings.HasPrefix(err.Error(), tt.want), err.Error())
			}
		})
	}
}

func TestAnchorhold_RecallSettings(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		exit    string
		want    vault.RecallSettings
		wantErr bool
	}{
		{
			name: "happy path - reads the recall settings",
			out:  `{"recall":{"enabled":true,"min_similarity":0.45}}`,
			exit: "0",
			want: vault.RecallSettings{Enabled: true, MinSimilarity: 0.45},
		},
		{
			name: "happy path - reads recall turned off",
			out:  `{"recall":{"enabled":false,"min_similarity":0.45}}`,
			exit: "0",
			want: vault.RecallSettings{MinSimilarity: 0.45},
		},
		{name: "error - no recall threshold", out: `{"recall":{"enabled":true}}`, exit: "0", wantErr: true},
		{name: "error - no recall switch", out: `{"recall":{"min_similarity":0.45}}`, exit: "0", wantErr: true},
		{name: "error - bad json", out: "not json secret", exit: "0", wantErr: true},
		{name: "error - non-zero exit", out: "secret", exit: "2", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			notes, dir := newFakeAnchorhold(t, tt.out, tt.exit)

			// when
			got, err := notes.RecallSettings(t.Context())

			// then
			if tt.wantErr {
				require.Error(t, err)
				require.True(t, strings.HasPrefix(err.Error(), "reading recall settings"), err.Error())
				require.NotContains(t, err.Error(), "secret")
				return
			}

			require.NoError(t, err)
			require.Equal(t, []string{"config", "show", "--json"}, readFakeArgs(t, dir))
			require.Equal(t, tt.want, got)
		})
	}
}

func TestAnchorhold_Slots(t *testing.T) {
	t.Run("error - waits for a free slot until the context ends", func(t *testing.T) {
		// given
		notes, dir := newFakeAnchorhold(t, "[]", "0")
		notes.Slots = make(chan struct{}, 1)
		notes.Slots <- struct{}{}

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		// when
		_, err := notes.Search(ctx, "q", 7)

		// then
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.True(t, strings.HasPrefix(err.Error(), "searching notes"))
		require.NoFileExists(t, filepath.Join(dir, "args"))
	})

	t.Run("happy path - frees the slot after each call", func(t *testing.T) {
		// given
		notes, _ := newFakeAnchorhold(t, "[]", "0")
		notes.Slots = make(chan struct{}, 1)

		// when
		_, first := notes.Search(t.Context(), "q", 7)
		_, second := notes.Search(t.Context(), "q", 7)

		// then
		require.NoError(t, first)
		require.NoError(t, second)
		require.Empty(t, notes.Slots)
	})
}
