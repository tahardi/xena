package main

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeVMShell struct {
	runs     [][]string
	checks   [][]string
	runErr   error
	checkErr error
}

func (f *fakeVMShell) run(_ context.Context, name string, args ...string) error {
	f.runs = append(f.runs, append([]string{name}, args...))
	return f.runErr
}

func (f *fakeVMShell) check(_ context.Context, name string, args ...string) error {
	f.checks = append(f.checks, append([]string{name}, args...))
	return f.checkErr
}

func newTestVMShellDeps(fake *fakeVMShell, shower *fakeShower, out *bytes.Buffer) vmShellDeps {
	return vmShellDeps{
		run:     fake.run,
		check:   fake.check,
		desktop: shower,
		out:     out,
		logger:  slog.New(slog.DiscardHandler),
	}
}

func writeTestSSHConfig(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ssh_config")
	require.NoError(t, os.WriteFile(path, []byte("Host xena-dev\n"), 0o600))

	return path
}

func TestRunVMShell(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		noConfig      bool
		checkErr      error
		runErr        error
		wantRun       []string
		wantCheck     bool
		wantNotice    bool
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:       "happy path - login shell with touch notice",
			checkErr:   errFakeSSH,
			wantRun:    []string{"ssh", "-F", "<cfg>", "xena-dev"},
			wantCheck:  true,
			wantNotice: true,
		},
		{
			name:      "happy path - command without notice when connected",
			args:      []string{"--", "uname", "-a"},
			wantRun:   []string{"ssh", "-F", "<cfg>", "xena-dev", "--", "uname", "-a"},
			wantCheck: true,
		},
		{name: "error - unknown argument", args: []string{"uname"}, wantErr: errVMShellUsage},
		{name: "error - dash dash without command", args: []string{"--"}, wantErr: errVMShellUsage},
		{
			name:          "error - no ssh config",
			noConfig:      true,
			wantErr:       fs.ErrNotExist,
			wantErrPrefix: "checking ssh config: ",
		},
		{
			name:          "error - ssh fails",
			runErr:        errFakeSSH,
			wantRun:       []string{"ssh", "-F", "<cfg>", "xena-dev"},
			wantCheck:     true,
			wantErr:       errFakeSSH,
			wantErrPrefix: "running ssh: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			cfg := writeTestSSHConfig(t)
			if tt.noConfig {
				cfg = filepath.Join(t.TempDir(), "ssh_config")
			}

			fake := &fakeVMShell{checkErr: tt.checkErr, runErr: tt.runErr}
			shower := &fakeShower{}
			var out bytes.Buffer
			deps := newTestVMShellDeps(fake, shower, &out)

			// when
			err := runVMShell(context.Background(), deps, cfg, tt.args)

			// then
			requireCmdErr(t, err, tt.wantErr, tt.wantErrPrefix)
			if tt.wantRun != nil {
				require.Equal(t, [][]string{replaceCfg(tt.wantRun, cfg)}, fake.runs)
			} else {
				require.Empty(t, fake.runs)
			}
			requireMasterCheck(t, fake, cfg, tt.wantCheck)
			require.Equal(t, tt.wantNotice, strings.Contains(out.String(), "touch your YubiKey to log into the VM"))
		})
	}
}

func TestRunVMCopy(t *testing.T) {
	tmp := t.TempDir()

	tests := []struct {
		name          string
		args          []string
		chdir         bool
		noConfig      bool
		checkErr      error
		runErr        error
		wantRun       []string
		wantNotice    bool
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:    "happy path - file into home",
			args:    []string{"/abs/f"},
			wantRun: []string{"scp", "-F", "<cfg>", "-r", "/abs/f", "xena-dev:"},
		},
		{
			name:       "happy path - file into home with touch notice",
			args:       []string{"/abs/f"},
			checkErr:   errFakeSSH,
			wantRun:    []string{"scp", "-F", "<cfg>", "-r", "/abs/f", "xena-dev:"},
			wantNotice: true,
		},
		{
			name:    "happy path - relative source becomes absolute",
			args:    []string{"f"},
			chdir:   true,
			wantRun: []string{"scp", "-F", "<cfg>", "-r", filepath.Join(tmp, "f"), "xena-dev:"},
		},
		{
			name:    "happy path - into a folder",
			args:    []string{"/abs/f", "notes/"},
			wantRun: []string{"scp", "-F", "<cfg>", "-r", "/abs/f", "xena-dev:notes/"},
		},
		{name: "error - no source", args: nil, wantErr: errVMCopyUsage},
		{name: "error - extra argument", args: []string{"a", "b", "c"}, wantErr: errVMCopyUsage},
		{
			name:          "error - no ssh config",
			args:          []string{"/abs/f"},
			noConfig:      true,
			wantErr:       fs.ErrNotExist,
			wantErrPrefix: "checking ssh config: ",
		},
		{
			name:          "error - scp fails",
			args:          []string{"/abs/f"},
			runErr:        errFakeSSH,
			wantRun:       []string{"scp", "-F", "<cfg>", "-r", "/abs/f", "xena-dev:"},
			wantErr:       errFakeSSH,
			wantErrPrefix: "running scp: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			cfg := writeTestSSHConfig(t)
			if tt.noConfig {
				cfg = filepath.Join(t.TempDir(), "ssh_config")
			}

			if tt.chdir {
				t.Chdir(tmp)
			}

			fake := &fakeVMShell{checkErr: tt.checkErr, runErr: tt.runErr}
			var out bytes.Buffer
			deps := newTestVMShellDeps(fake, &fakeShower{}, &out)

			// when
			err := runVMCopy(context.Background(), deps, cfg, tt.args)

			// then
			requireCmdErr(t, err, tt.wantErr, tt.wantErrPrefix)
			if tt.wantRun != nil {
				require.Equal(t, [][]string{replaceCfg(tt.wantRun, cfg)}, fake.runs)
			} else {
				require.Empty(t, fake.runs)
			}
			requireMasterCheck(t, fake, cfg, tt.wantRun != nil)
			require.Equal(t, tt.wantNotice, strings.Contains(out.String(), "touch your YubiKey to copy into the VM"))
		})
	}
}

func replaceCfg(args []string, cfg string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = strings.ReplaceAll(arg, "<cfg>", cfg)
	}

	return out
}

func requireMasterCheck(t *testing.T, fake *fakeVMShell, cfg string, want bool) {
	t.Helper()

	if !want {
		require.Empty(t, fake.checks)
		return
	}

	require.Equal(t, [][]string{{"ssh", "-F", cfg, "-O", "check", "xena-dev"}}, fake.checks)
}
