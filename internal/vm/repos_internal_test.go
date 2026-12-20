package vm

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const mapleReposConfig = `{"projects": [` +
	`{"name": "anchorhold", "repo": "tahardi/anchorhold"}, ` +
	`{"name": "xena", "repo": "tahardi/xena", "otherRepos": ["tahardi/dotclaude", "tahardi/pluckmd"]}]}`

func TestVMRepos(t *testing.T) {
	tests := []struct {
		name         string
		repos        []string
		mapleConfig  string
		missing      bool
		want         []string
		wantWarnings []string
	}{
		{
			name:        "happy path - adds desktop project and other repos once",
			repos:       []string{"tahardi/xena", "tahardi/dotclaude"},
			mapleConfig: mapleReposConfig,
			want:        []string{"tahardi/anchorhold", "tahardi/pluckmd"},
		},
		{
			name:        "happy path - project without repo adds nothing",
			repos:       []string{"tahardi/xena"},
			mapleConfig: `{"projects": [{"name": "xena"}]}`,
		},
		{
			name:         "happy path - bad name skipped with warning",
			repos:        []string{"tahardi/xena"},
			mapleConfig:  `{"projects": [{"repo": "tahardi/../etc", "otherRepos": ["tahardi/maple"]}]}`,
			want:         []string{"tahardi/maple"},
			wantWarnings: []string{`skipping repo "tahardi/../etc" in the Maple config: not a tahardi repo name`},
		},
		{
			name:         "happy path - missing desktop config keeps vm.yaml repos",
			repos:        []string{"tahardi/xena"},
			missing:      true,
			wantWarnings: []string{"no Maple config at "},
		},
		{
			name:         "happy path - unreadable desktop config keeps vm.yaml repos",
			repos:        []string{"tahardi/xena"},
			mapleConfig:  "nope",
			wantWarnings: []string{"skipping the repos in the Maple config: parsing maple config: "},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "config.json")
			if !tt.missing {
				path = writeMapleConfig(t, tt.mapleConfig)
			}

			// when
			got, warnings := vmRepos(tt.repos, path)

			// then
			require.Equal(t, tt.want, got)
			require.Len(t, warnings, len(tt.wantWarnings))

			for i, want := range tt.wantWarnings {
				require.Contains(t, warnings[i], want)
			}
		})
	}
}

func TestCloneRepos(t *testing.T) {
	tests := []struct {
		name       string
		responses  []response
		wantLines  []string
		wantOut    string
		wantPrefix string
	}{
		{
			name: "happy path - clones vm.yaml and desktop repos",
			responses: []response{
				{Match: "agent repo-clone tahardi/xena"},
				{Match: "agent repo-clone tahardi/anchorhold"},
			},
			wantLines: []string{"agent repo-clone tahardi/xena", "agent repo-clone tahardi/anchorhold"},
			wantOut:   `skipping repo "bad" in the Maple config`,
		},
		{
			name: "happy path - desktop repo clone failure only warns",
			responses: []response{
				{Match: "agent repo-clone tahardi/xena"},
				{Match: "agent repo-clone tahardi/anchorhold", Err: errFake},
			},
			wantLines: []string{"agent repo-clone tahardi/xena", "agent repo-clone tahardi/anchorhold"},
			wantOut:   "skipping a repo from the Maple config, so the VM goes without it: cloning tahardi/anchorhold: ",
		},
		{
			name:       "error - vm.yaml clone fails",
			responses:  []response{{Match: "agent repo-clone tahardi/xena", Err: errFake}},
			wantLines:  []string{"agent repo-clone tahardi/xena"},
			wantPrefix: "cloning tahardi/xena: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := writeMapleConfig(t, `{"projects": [{"repo": "tahardi/anchorhold", "otherRepos": ["bad"]}]}`)
			fake := newFakeExec(t, tt.responses)
			out := &bytes.Buffer{}

			// when
			err := CloneRepos(
				context.Background(),
				fakeAgent{exec: fake},
				[]string{"tahardi/xena"},
				path,
				out,
				slog.New(slog.DiscardHandler),
			)

			// then
			requireErr(t, err, nil, tt.wantPrefix)
			require.Equal(t, tt.wantLines, fake.lines())
			require.Contains(t, out.String(), tt.wantOut)
		})
	}
}
