package vault_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vault"
)

func newRecall(t *testing.T, notes *fakeNotes) *vault.Recall {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Learning"), 0o700))
	return vault.NewRecall(notes, vault.NewPolicy(root), "tech", 0.5)
}

func TestRecall_Find(t *testing.T) {
	hits := []vault.SearchResult{
		{Path: "Learning/a.md", Heading: "A > One", Snippet: "alpha", Similarity: new(0.8)},
		{Path: "Learning/b.md", Heading: "B", Snippet: "beta", Similarity: new(0.3)},
		{Path: "Learning/c.md", Snippet: "gamma"},
		{Path: ".hidden/d.md", Snippet: "delta", Similarity: new(0.9)},
	}
	long := strings.Repeat("é", 2000)

	tests := []struct {
		name        string
		results     []vault.SearchResult
		searchErr   error
		before      []string
		prompt      string
		wantQueries []string
		wantHas     []string
		wantMissing []string
		wantEmpty   bool
		wantErr     bool
	}{
		{
			name:        "happy path - keeps hits above the threshold",
			results:     hits,
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantHas:     []string{"[tech:Learning/a.md > A > One]\nalpha"},
			wantMissing: []string{"Learning/b.md", "Learning/c.md", ".hidden/d.md"},
		},
		{
			name:        "happy path - skips sections already shown",
			results:     hits,
			before:      []string{"how does alpha work"},
			prompt:      "tell me about alpha again",
			wantQueries: []string{"how does alpha work", "tell me about alpha again"},
			wantEmpty:   true,
		},
		{
			name:      "happy path - skips short prompts",
			results:   hits,
			prompt:    "  alpha work  ",
			wantEmpty: true,
		},
		{
			name:        "happy path - strips a leading command",
			results:     hits,
			prompt:      "/card:run  explain alpha work",
			wantQueries: []string{"explain alpha work"},
			wantHas:     []string{"[tech:Learning/a.md > A > One]\nalpha"},
		},
		{
			name:      "happy path - a bare command is too short",
			results:   hits,
			prompt:    "/card XENA-1 now",
			wantEmpty: true,
		},
		{
			name: "happy path - cuts excerpts to the limit",
			results: []vault.SearchResult{
				{Path: "Learning/a.md", Snippet: long, Similarity: new(0.9)},
				{Path: "Learning/b.md", Snippet: long, Similarity: new(0.8)},
				{Path: "Learning/c.md", Snippet: long, Similarity: new(0.7)},
			},
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantHas:     []string{"[tech:Learning/a.md]\n", "[tech:Learning/b.md]\n", "[tech:Learning/c.md]\n", "…"},
		},
		{
			name:        "error - search fails",
			searchErr:   errAnchorhold,
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantErr:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			notes := &fakeNotes{semantic: tt.results, semanticErr: tt.searchErr}
			recall := newRecall(t, notes)
			for _, prompt := range tt.before {
				_, err := recall.Find(t.Context(), prompt, "s1")
				require.NoError(t, err)
			}

			// when
			got, err := recall.Find(t.Context(), tt.prompt, "s1")

			// then
			require.Equal(t, tt.wantQueries, notes.queries)

			if tt.wantErr {
				require.Error(t, err)
				require.True(t, strings.HasPrefix(err.Error(), "recalling notes:"), err.Error())
				return
			}

			require.NoError(t, err)
			if tt.wantEmpty {
				require.Empty(t, got)
				return
			}

			require.LessOrEqual(t, utf8.RuneCountInString(got), 1000)
			require.Equal(t, 3, notes.searchLimit)
			for _, want := range tt.wantHas {
				require.Contains(t, got, want)
			}

			for _, missing := range tt.wantMissing {
				require.NotContains(t, got, missing)
			}
		})
	}
}

func TestRecall_Reset(t *testing.T) {
	hits := []vault.SearchResult{{Path: "Learning/a.md", Snippet: "alpha", Similarity: new(0.8)}}
	const prompt = "how does alpha work"

	t.Run("happy path - shows a section again after a reset", func(t *testing.T) {
		// given
		recall := newRecall(t, &fakeNotes{semantic: hits})
		first, err := recall.Find(t.Context(), prompt, "s1")
		require.NoError(t, err)
		require.NotEmpty(t, first)

		// when
		recall.Reset("s1")

		// then
		got, err := recall.Find(t.Context(), prompt, "s1")
		require.NoError(t, err)
		require.Equal(t, first, got)
	})

	t.Run("happy path - keeps other sessions", func(t *testing.T) {
		// given
		recall := newRecall(t, &fakeNotes{semantic: hits})
		_, err := recall.Find(t.Context(), prompt, "s1")
		require.NoError(t, err)

		// when
		recall.Reset("s2")

		// then
		got, err := recall.Find(t.Context(), prompt, "s1")
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("happy path - forgets the oldest session past the cap", func(t *testing.T) {
		// given
		recall := newRecall(t, &fakeNotes{semantic: hits})
		_, err := recall.Find(t.Context(), prompt, "s0")
		require.NoError(t, err)

		// when
		for i := range vault.MaxRecallSessions {
			_, err := recall.Find(t.Context(), prompt, "other-"+strconv.Itoa(i))
			require.NoError(t, err)
		}

		// then
		got, err := recall.Find(t.Context(), prompt, "s0")
		require.NoError(t, err)
		require.NotEmpty(t, got)
	})
}
