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

	return newRecallWith(t, notes, vault.RecallSettings{Enabled: true, MinSimilarity: 0.5})
}

func newRecallWith(t *testing.T, notes *fakeNotes, settings vault.RecallSettings) *vault.Recall {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Learning"), 0o700))
	return vault.NewRecall(notes, vault.NewPolicy(root), "tech", settings)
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
		later       []vault.SearchResult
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
			name: "happy path - keeps a hit at the threshold",
			results: []vault.SearchResult{
				{Path: "Learning/a.md", Snippet: "alpha", Similarity: new(0.5)},
			},
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantHas:     []string{"[tech:Learning/a.md]\nalpha"},
		},
		{
			name:    "happy path - shows only the new section of a mix",
			results: hits,
			before:  []string{"how does alpha work"},
			later: []vault.SearchResult{
				hits[0],
				{Path: "Learning/e.md", Heading: "E", Snippet: "epsilon", Similarity: new(0.7)},
			},
			prompt:      "tell me about alpha again",
			wantQueries: []string{"how does alpha work", "tell me about alpha again"},
			wantHas:     []string{"[tech:Learning/e.md > E]\nepsilon"},
			wantMissing: []string{"Learning/a.md"},
		},
		{
			name: "happy path - keeps the best three unseen hits",
			results: []vault.SearchResult{
				{Path: "Learning/a.md", Snippet: "a", Similarity: new(0.9)},
				{Path: "Learning/b.md", Snippet: "b", Similarity: new(0.8)},
				{Path: "Learning/c.md", Snippet: "c", Similarity: new(0.7)},
				{Path: "Learning/e.md", Snippet: "e", Similarity: new(0.6)},
			},
			before:      []string{"how does alpha work"},
			prompt:      "tell me about alpha again",
			wantQueries: []string{"how does alpha work", "tell me about alpha again"},
			wantHas:     []string{"[tech:Learning/e.md]\ne"},
			wantMissing: []string{"Learning/a.md", "Learning/b.md", "Learning/c.md"},
		},
		{
			name: "happy path - shows a note's tags",
			results: []vault.SearchResult{
				{Path: "Projects/v.md", Snippet: "vm", Tags: []string{"xena-vm", "x"}, Similarity: new(0.9)},
			},
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantHas:     []string{"[tech:Projects/v.md]\ntags: xena-vm, x\nvm"},
		},
		{
			name: "happy path - leaves out an empty tag list",
			results: []vault.SearchResult{
				{Path: "Learning/a.md", Snippet: "alpha", Tags: []string{}, Similarity: new(0.9)},
			},
			prompt:      "how does alpha work",
			wantQueries: []string{"how does alpha work"},
			wantHas:     []string{"[tech:Learning/a.md]\nalpha"},
			wantMissing: []string{"tags:"},
		},
		{
			name:        "happy path - cuts a long prompt by characters",
			results:     hits,
			prompt:      strings.Repeat("é ", 600),
			wantQueries: []string{strings.Repeat("é ", 500)},
			wantHas:     []string{"[tech:Learning/a.md > A > One]\nalpha"},
		},
		{
			name:        "happy path - cuts a long prompt",
			results:     hits,
			prompt:      strings.Repeat("word ", 300),
			wantQueries: []string{strings.Repeat("word ", 200)},
			wantHas:     []string{"[tech:Learning/a.md > A > One]\nalpha"},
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

			if tt.later != nil {
				notes.semantic = tt.later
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
			require.Equal(t, 20, notes.searchLimit)
			for _, want := range tt.wantHas {
				require.Contains(t, got, want)
			}

			for _, missing := range tt.wantMissing {
				require.NotContains(t, got, missing)
			}
		})
	}

	t.Run("happy path - shows the best chunk of a section once", func(t *testing.T) {
		// given
		notes := &fakeNotes{semantic: []vault.SearchResult{
			{Path: "Learning/a.md", Heading: "A", Snippet: "first chunk", Similarity: new(0.9)},
			{Path: "Learning/a.md", Heading: "A", Snippet: "second chunk", Similarity: new(0.8)},
			{Path: "Learning/a.md", Heading: "B", Snippet: "other section", Similarity: new(0.7)},
		}}
		recall := newRecall(t, notes)

		// when
		got, err := recall.Find(t.Context(), "how does the gateway work", "s1")

		// then
		require.NoError(t, err)
		require.Contains(t, got, "first chunk")
		require.Contains(t, got, "[tech:Learning/a.md > B]")
		require.NotContains(t, got, "second chunk")
		require.Equal(t, 1, strings.Count(got, "[tech:Learning/a.md > A]"))
	})

	t.Run("happy path - adds nothing when recall is off", func(t *testing.T) {
		// given
		notes := &fakeNotes{semantic: []vault.SearchResult{
			{Path: "Learning/a.md", Heading: "A", Snippet: "alpha", Similarity: new(0.9)},
		}}
		recall := newRecallWith(t, notes, vault.RecallSettings{MinSimilarity: 0.5})

		// when
		got, err := recall.Find(t.Context(), "how does the gateway work", "s1")

		// then
		require.NoError(t, err)
		require.Empty(t, got)
		require.Empty(t, notes.queries)
	})

	t.Run("happy path - starts the shown list over when full", func(t *testing.T) {
		// given
		first := []vault.SearchResult{{Path: "Learning/first.md", Snippet: "first", Similarity: new(0.9)}}
		notes := &fakeNotes{semantic: first}
		recall := newRecall(t, notes)
		_, err := recall.Find(t.Context(), "how does alpha work", "s1")
		require.NoError(t, err)

		// when
		for i := range vault.MaxRecallShown {
			notes.semantic = []vault.SearchResult{
				{Path: "Learning/n" + strconv.Itoa(i) + ".md", Snippet: "n", Similarity: new(0.9)},
			}
			_, err := recall.Find(t.Context(), "how does alpha work", "s1")
			require.NoError(t, err)
		}

		// then
		notes.semantic = first
		got, err := recall.Find(t.Context(), "how does alpha work", "s1")
		require.NoError(t, err)
		require.Contains(t, got, "[tech:Learning/first.md]\nfirst")
	})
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
