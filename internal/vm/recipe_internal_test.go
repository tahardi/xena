package vm

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/config"
)

const skType = "sk-ssh-ed25519@openssh.com"

func testKeys(t *testing.T) [3]string {
	t.Helper()

	var keys [3]string
	for i, name := range []string{"interactive", "backup", "carry"} {
		keys[i] = skType + " " + ed25519Blob(t, skType, nil) + " " + name
	}

	return keys
}

func changedParts(a, b Recipe) []string {
	var changed []string
	for part, sum := range a.Parts {
		if b.Parts[part] != sum {
			changed = append(changed, part)
		}
	}

	for part := range b.Parts {
		if _, ok := a.Parts[part]; !ok {
			changed = append(changed, part)
		}
	}

	slices.Sort(changed)

	return changed
}

func TestNewRecipe(t *testing.T) {
	tests := []struct {
		name          string
		change        func(c *config.VM, keys *[3]string)
		want          []string
		wantInstalled Installed
	}{
		{
			name:   "happy path - same inputs give the same recipe",
			change: func(*config.VM, *[3]string) {},
		},
		{
			name:   "happy path - image sha",
			change: func(c *config.VM, _ *[3]string) { c.Image.SHA256 = strings.Repeat("b", 64) },
			want:   []string{"image"},
		},
		{
			name:   "happy path - proxy port",
			change: func(c *config.VM, _ *[3]string) { c.ProxyPort = 3129 },
			want:   []string{"image", "network"},
		},
		{
			name:   "happy path - disk size",
			change: func(c *config.VM, _ *[3]string) { c.DiskGiB++ },
			want:   []string{"disk"},
		},
		{
			name:   "happy path - cpus",
			change: func(c *config.VM, _ *[3]string) { c.CPUs++ },
			want:   []string{"machine"},
		},
		{
			name:   "happy path - memory",
			change: func(c *config.VM, _ *[3]string) { c.MemoryMiB++ },
			want:   []string{"machine"},
		},
		{
			name:   "happy path - vm name",
			change: func(c *config.VM, _ *[3]string) { c.Name = "xena-other" },
			want:   []string{"network"},
		},
		{
			name:   "happy path - vm address",
			change: func(c *config.VM, _ *[3]string) { c.Network.VMAddress = "192.168.150.11" },
			want:   []string{"network"},
		},
		{
			name: "happy path - interactive key",
			change: func(_ *config.VM, keys *[3]string) {
				keys[0] = skType + " " + ed25519Blob(t, skType, nil) + " other"
			},
			want: []string{"keys"},
		},
		{
			name: "happy path - backup key",
			change: func(_ *config.VM, keys *[3]string) {
				keys[1] = skType + " " + ed25519Blob(t, skType, nil) + " other"
			},
			want: []string{"keys"},
		},
		{
			name: "happy path - carry key",
			change: func(_ *config.VM, keys *[3]string) {
				keys[2] = skType + " " + ed25519Blob(t, skType, nil) + " other"
			},
			want: []string{"keys"},
		},
		{
			name:   "happy path - git name",
			change: func(c *config.VM, _ *[3]string) { c.Git.Name = "other" },
			want:   []string{"git"},
		},
		{
			name:   "happy path - git email",
			change: func(c *config.VM, _ *[3]string) { c.Git.Email = "other@example.com" },
			want:   []string{"git"},
		},
		{
			name:   "happy path - claude version",
			change: func(c *config.VM, _ *[3]string) { c.ClaudeCodeVersion = "9.9.9" },
			want:   []string{"claude"},
		},
		{
			name:   "happy path - npm version",
			change: func(c *config.VM, _ *[3]string) { c.NpmVersion = "9.9.9" },
			want:   []string{"claude"},
		},
		{
			name:   "happy path - dotclaude ref",
			change: func(c *config.VM, _ *[3]string) { c.DotclaudeRef = strings.Repeat("c", 40) },
			want:   []string{"dotclaude"},
		},
		{
			name: "happy path - installed versions are recorded, not compared",
			change: func(c *config.VM, _ *[3]string) {
				c.XenaVersion = "v0.5.63"
				c.DotclaudeRef = strings.Repeat("c", 40)
				c.ClaudeCodeVersion = "2.1.3"
			},
			want: []string{"claude", "dotclaude"},
			wantInstalled: Installed{
				Xena:       "v0.5.63",
				Dotclaude:  strings.Repeat("c", 40),
				ClaudeCode: "2.1.3",
			},
		},
		{
			name:   "happy path - repo order",
			change: func(c *config.VM, _ *[3]string) { slices.Reverse(c.Repos) },
			want:   []string{"repos"},
		},
		{
			name:   "happy path - repo added",
			change: func(c *config.VM, _ *[3]string) { c.Repos = append(c.Repos, "tahardi/other") },
			want:   []string{"repos"},
		},
		{
			name: "happy path - settings outside the recipe",
			change: func(c *config.VM, _ *[3]string) {
				c.PromptTimeoutSeconds++
				c.Grant.MaxHours++
				c.Expose.IPhoneAddress = "192.168.1.51"
				c.Image.URL = "https://example.com/other.img"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			cfg, err := config.LoadVM("../../config/vm.yaml")
			require.NoError(t, err)

			cfg.Repos = []string{"tahardi/xena", "tahardi/maple"}

			keys := testKeys(t)
			before, err := NewRecipe(cfg, keys[0], keys[1], keys[2])
			require.NoError(t, err)

			tt.change(&cfg, &keys)

			// when
			after, err := NewRecipe(cfg, keys[0], keys[1], keys[2])

			// then
			require.NoError(t, err)
			require.Equal(t, tt.want, changedParts(before, after))
			require.Empty(t, Diff(after, Recipe{Version: after.Version, Parts: after.Parts}))

			if tt.wantInstalled != (Installed{}) {
				require.Equal(t, tt.wantInstalled, after.Installed)
			}
		})
	}

	t.Run("happy path - lists embedded files", func(t *testing.T) {
		// given
		cfg, err := config.LoadVM("../../config/vm.yaml")
		require.NoError(t, err)

		keys := testKeys(t)

		guards, err := filepath.Glob("../../vm/guard/*.sh")
		require.NoError(t, err)
		require.NotEmpty(t, guards)

		// when
		r, err := NewRecipe(cfg, keys[0], keys[1], keys[2])

		// then
		require.NoError(t, err)
		require.Equal(t, 1, r.Version)

		for _, part := range []string{
			"vm/agent/xena-agent",
			"vm/cloud-init/user-data.tmpl",
			"vm/cloud-init/files/firstboot.sh",
		} {
			require.Regexp(t, `^[0-9a-f]{64}$`, r.Parts[part], part)
		}

		for _, guard := range guards {
			part := "vm/guard/" + filepath.Base(guard)
			require.Regexp(t, `^[0-9a-f]{64}$`, r.Parts[part], part)
		}

		require.NotContains(t, r.Parts, "vm/cloud-init/prepare-user-data.tmpl")
		require.NotContains(t, r.Parts, "vm/cloud-init/files/prepare.sh")
	})
}

func TestWriteRecipe(t *testing.T) {
	t.Run("happy path - writes a 0600 file that reads back equal", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "missing", "vm-recipe.json")
		want := Recipe{Version: 1, Parts: map[string]string{"claude": "aa", "image": "bb"}}

		// when
		err := WriteRecipe(path, want)

		// then
		require.NoError(t, err)

		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

		got, err := ReadRecipe(path)
		require.NoError(t, err)
		require.Equal(t, want, got)
	})
}

func TestReadRecipe(t *testing.T) {
	tests := []struct {
		name          string
		content       *string
		want          Recipe
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:    "happy path - recipe without installed block",
			content: new(`{"version":1,"parts":{}}`),
			want:    Recipe{Version: 1, Parts: map[string]string{}},
		},
		{
			name:          "error - missing file",
			wantErr:       fs.ErrNotExist,
			wantErrPrefix: "reading vm recipe: ",
		},
		{
			name:          "error - not json",
			content:       new("not json"),
			wantErrPrefix: "parsing vm recipe: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "vm-recipe.json")
			if tt.content != nil {
				require.NoError(t, os.WriteFile(path, []byte(*tt.content), 0o600))
			}

			// when
			got, err := ReadRecipe(path)

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			require.Equal(t, tt.want, got)
		})
	}
}

func writeKeyFiles(t *testing.T) [3]string {
	t.Helper()

	dir := t.TempDir()
	keys := testKeys(t)

	var paths [3]string
	for i, key := range keys {
		paths[i] = filepath.Join(dir, strings.Fields(key)[2]+".pub")
		require.NoError(t, os.WriteFile(paths[i], []byte(key+"\n"), 0o600))
	}

	return paths
}

func TestMachine_CheckRecipe(t *testing.T) {
	tests := []struct {
		name          string
		stamp         func(r Recipe) *Recipe
		noKey         bool
		notJSON       bool
		mainSHA       string
		lsRemoteErr   error
		want          string
		wantRecorded  bool
		wantChecked   bool
		wantChanges   []Change
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:         "happy path - matches the stamp",
			stamp:        func(r Recipe) *Recipe { return &r },
			want:         "up to date",
			wantRecorded: true,
			wantChecked:  true,
		},
		{
			name:         "happy path - dotclaude main moved",
			stamp:        func(r Recipe) *Recipe { return &r },
			mainSHA:      strings.Repeat("b", 40),
			want:         "update in place with make vm-update: dotclaude",
			wantRecorded: true,
			wantChecked:  true,
			wantChanges:  []Change{{Part: "dotclaude"}},
			wantErr:      ErrStale,
		},
		{
			name:         "happy path - dotclaude main unreadable",
			stamp:        func(r Recipe) *Recipe { return &r },
			lsRemoteErr:  errLsRemote,
			want:         "up to date",
			wantRecorded: true,
		},
		{
			name: "happy path - dotclaude main unreadable and claude changed",
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				return &r
			},
			lsRemoteErr:  errLsRemote,
			want:         "update in place with make vm-update: claude",
			wantRecorded: true,
			wantChanges:  []Change{{Part: "claude"}},
			wantErr:      ErrStale,
		},
		{
			name: "error - stamp differs",
			stamp: func(r Recipe) *Recipe {
				r.Parts["vm/agent/xena-agent"] = "old"
				r.Parts["image"] = "old"
				return &r
			},
			want:         "update in place with make vm-update: vm/agent/xena-agent; rebuild: image",
			wantRecorded: true,
			wantChecked:  true,
			wantChanges:  []Change{{Part: "image", Rebuild: true}, {Part: "vm/agent/xena-agent"}},
			wantErr:      ErrStale,
		},
		{
			name:          "error - stamp not json",
			stamp:         func(Recipe) *Recipe { return nil },
			notJSON:       true,
			want:          "unknown",
			wantErrPrefix: "checking vm recipe: parsing vm recipe: ",
		},
		{
			name:        "error - no stamp",
			stamp:       func(Recipe) *Recipe { return nil },
			want:        "not recorded, rebuild with make vm-rebuild to record it",
			wantChecked: true,
			wantErr:     ErrStale,
		},
		{
			name:          "error - key missing",
			stamp:         func(r Recipe) *Recipe { return &r },
			noKey:         true,
			want:          "unknown",
			wantErrPrefix: "checking vm recipe: reading ssh key: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			t.Setenv("XENA_STATE_DIR", t.TempDir())

			cfg, err := config.LoadVM("../../config/vm.yaml")
			require.NoError(t, err)

			keys := writeKeyFiles(t)
			m := NewMachine(cfg, t.TempDir(), "", keys[0], keys[1], keys[2], nil, nil, 0, slog.New(slog.DiscardHandler))

			mainSHA := dotclaudeMain
			if tt.mainSHA != "" {
				mainSHA = tt.mainSHA
			}
			m.run = newFakeExec(t, []response{lsRemoteResponse(mainSHA, tt.lsRemoteErr)}).run

			m.config.DotclaudeRef = dotclaudeMain
			current, err := m.Recipe()
			require.NoError(t, err)
			m.config.DotclaudeRef = ""

			if stamp := tt.stamp(current); stamp != nil {
				require.NoError(t, WriteRecipe(RecipePath(), *stamp))
			}

			if tt.notJSON {
				require.NoError(t, os.WriteFile(RecipePath(), []byte("not json"), 0o600))
			}

			if tt.noKey {
				require.NoError(t, os.Remove(keys[1]))
			}

			// when
			got, err := m.CheckRecipe(context.Background())

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			require.Equal(t, tt.want, got.Detail)
			require.Equal(t, tt.wantRecorded, got.Recorded)
			require.Equal(t, tt.wantChecked, got.DotclaudeChecked)
			require.Equal(t, tt.wantChanges, got.Changes)
		})
	}
}
