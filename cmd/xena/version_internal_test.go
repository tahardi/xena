package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/health"
)

var errFakeLsRemote = errors.New("ls-remote failed")

func fakeLsRemote(t *testing.T, tags []string, err error) health.Command {
	t.Helper()

	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		require.Equal(t, "git", name)
		require.Equal(t, []string{"ls-remote", "--tags", "--refs", "https://github.com/tahardi/xena.git"}, args)

		var out strings.Builder
		for _, tag := range tags {
			out.WriteString(strings.Repeat("a", 40) + "\trefs/tags/" + tag + "\n")
		}

		return []byte(out.String()), err
	}
}

func TestLatestRelease(t *testing.T) {
	gitScript := "echo 'fatal: unable to access github' >&2; echo more >&2; exit 128"
	_, gitErr := exec.CommandContext(context.Background(), "sh", "-c", gitScript).Output()

	tests := []struct {
		name          string
		tags          []string
		runErr        error
		want          string
		wantErr       error
		wantErrPrefix string
		wantErrText   string
	}{
		{
			name: "happy path - highest by number",
			tags: []string{"v0.5.9", "v0.5.10", "v0.5.62"},
			want: "v0.5.62",
		},
		{
			name: "happy path - skips non-release tags",
			tags: []string{"v1.0.0-rc1", "trace-abc", "v0.6", "v0.5.1"},
			want: "v0.5.1",
		},
		{
			name:          "error - ls-remote fails",
			runErr:        errFakeLsRemote,
			wantErr:       errFakeLsRemote,
			wantErrPrefix: "finding latest xena release: ",
		},
		{
			name:          "error - ls-remote exits with git's message",
			runErr:        gitErr,
			wantErr:       gitErr,
			wantErrPrefix: "finding latest xena release: ",
			wantErrText:   "finding latest xena release: exit status 128: fatal: unable to access github",
		},
		{
			name:          "error - no release tags",
			tags:          []string{"trace-abc"},
			wantErr:       errNoRelease,
			wantErrPrefix: "finding latest xena release: no v* release tags",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			run := fakeLsRemote(t, tt.tags, tt.runErr)

			// when
			got, err := latestRelease(context.Background(), run)

			// then
			if tt.wantErrPrefix != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())

				if tt.wantErrText != "" {
					require.EqualError(t, err, tt.wantErrText)
				}

				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestUpdateAvailable(t *testing.T) {
	tests := []struct {
		installed string
		latest    string
		want      bool
	}{
		{installed: "v0.5.61", latest: "v0.5.62", want: true},
		{installed: "v0.5.62", latest: "v0.5.62", want: false},
		{installed: "v0.6.0", latest: "v0.5.62", want: false},
		{installed: "v0.9.0", latest: "v0.10.0", want: true},
		{installed: "dev", latest: "v0.5.62", want: false},
		{installed: "try", latest: "v0.5.62", want: false},
		{installed: "trace-abc1234", latest: "v0.5.62", want: false},
		{installed: "v0.5.61", latest: "", want: false},
		{installed: "v0.5.61", latest: "v1.0.0-rc1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.installed+" against "+tt.latest, func(t *testing.T) {
			// given
			installed, latest := tt.installed, tt.latest

			// when
			got := updateAvailable(installed, latest)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestRunVersion(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		installed     string
		tags          []string
		runErr        error
		want          string
		wantErrPrefix string
	}{
		{
			name: "happy path - plain",
			want: "v0.5.61\n",
		},
		{
			name: "happy path - json",
			args: []string{"--json"},
			tags: []string{"v0.5.61", "v0.5.62"},
			want: `{"version":1,"installed":"v0.5.61","latest":"v0.5.62","update_available":true}` + "\n",
		},
		{
			name:      "happy path - json dev build",
			args:      []string{"--json"},
			installed: "dev",
			tags:      []string{"v0.5.62"},
			want:      `{"version":1,"installed":"dev","latest":"v0.5.62","update_available":false}` + "\n",
		},
		{
			name:   "happy path - json offline",
			args:   []string{"--json"},
			runErr: errFakeLsRemote,
			want: `{"version":1,"installed":"v0.5.61","latest":"","update_available":false,` +
				`"error":"finding latest xena release: ls-remote failed"}` + "\n",
		},
		{
			name:          "error - unknown flag",
			args:          []string{"--bogus"},
			wantErrPrefix: "parsing version flags: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			lookups := 0
			lsRemote := fakeLsRemote(t, tt.tags, tt.runErr)
			run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
				lookups++
				return lsRemote(ctx, name, args...)
			}

			installed := cmp.Or(tt.installed, "v0.5.61")

			var out bytes.Buffer

			// when
			err := runVersion(context.Background(), tt.args, &out, installed, run)

			// then
			if tt.wantErrPrefix != "" {
				require.Error(t, err)
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				require.Zero(t, lookups)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, out.String())

			if tt.args == nil {
				require.Zero(t, lookups)
			}
		})
	}
}
