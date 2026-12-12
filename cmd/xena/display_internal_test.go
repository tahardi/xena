package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const fakeRemoteSuffix = ":/run/xena-display/vnc.sock"

var (
	errFakeSSH    = errors.New("no ssh")
	errFakeViewer = errors.New("exit status 1")
	errFakeNotify = errors.New("no notifier")
	errFakeExit   = errors.New("exit status 255")
)

type fakeDisplay struct {
	startErr   error
	makeSock   bool
	exitErr    error
	exitEarly  bool
	runErr     error
	cancelWait bool
	cancelRun  bool
	cancel     context.CancelFunc
	started    []string
	ran        []string
	stopped    bool
	sockAtRun  bool
}

func (f *fakeDisplay) start(_ context.Context, name string, args ...string) (func(), <-chan error, error) {
	f.started = append([]string{name}, args...)

	if f.startErr != nil {
		return nil, nil, f.startErr
	}

	done := make(chan error, 1)
	if f.exitEarly {
		done <- f.exitErr
	}

	if f.cancelWait {
		f.cancel()
	}

	if f.makeSock {
		local := args[len(args)-2]
		local = local[:len(local)-len(fakeRemoteSuffix)]

		if err := os.WriteFile(local, nil, 0o600); err != nil {
			return nil, nil, err
		}
	}

	return func() { f.stopped = true }, done, nil
}

func (f *fakeDisplay) run(_ context.Context, name string, args ...string) error {
	f.ran = append([]string{name}, args...)

	_, err := os.Stat(args[len(args)-1])
	f.sockAtRun = err == nil

	if f.cancelRun {
		f.cancel()
	}

	return f.runErr
}

func TestRunDisplay(t *testing.T) {
	tests := []struct {
		name        string
		fake        *fakeDisplay
		notifyErr   error
		stale       bool
		noProfile   bool
		wantErr     string
		wantRan     bool
		wantStopped bool
	}{
		{
			name:        "happy path - socket appears and viewer exits",
			fake:        &fakeDisplay{makeSock: true},
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - stale socket is removed first",
			fake:        &fakeDisplay{makeSock: true},
			stale:       true,
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - notification fails",
			fake:        &fakeDisplay{makeSock: true},
			notifyErr:   errFakeNotify,
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - ctrl-c while the viewer is open",
			fake:        &fakeDisplay{makeSock: true, cancelRun: true, runErr: errFakeViewer},
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - ctrl-c while waiting for the socket",
			fake:        &fakeDisplay{cancelWait: true},
			wantStopped: true,
		},
		{
			name:    "error - ssh fails to start",
			fake:    &fakeDisplay{startErr: errFakeSSH},
			wantErr: "starting ssh forward: no ssh",
		},
		{
			name:        "error - ssh exits before the socket appears",
			fake:        &fakeDisplay{exitEarly: true, exitErr: errFakeExit},
			wantErr:     "starting ssh forward: exit status 255",
			wantStopped: true,
		},
		{
			name:        "error - ssh exits cleanly before the socket appears",
			fake:        &fakeDisplay{exitEarly: true},
			wantErr:     "starting ssh forward: ssh exited",
			wantStopped: true,
		},
		{
			name:        "error - socket never appears",
			fake:        &fakeDisplay{},
			stale:       true,
			wantErr:     "waiting for display socket: timed out after 20ms",
			wantStopped: true,
		},
		{
			name:        "error - viewer fails",
			fake:        &fakeDisplay{makeSock: true, runErr: errFakeViewer},
			wantErr:     "running vncviewer: exit status 1",
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:      "error - the display profile is not loaded",
			fake:      &fakeDisplay{makeSock: true},
			noProfile: true,
			wantErr:   "missing the xena-display AppArmor profile; rerun make install or enable AppArmor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			stateDir := filepath.Join(t.TempDir(), "state")
			sshConfig := "/cfg/ssh_config"
			local := filepath.Join(stateDir, "display", "vnc.sock")

			if tt.stale {
				require.NoError(t, os.MkdirAll(filepath.Dir(local), 0o700))
				require.NoError(t, os.WriteFile(local, nil, 0o600))
			}

			profiles := t.TempDir()
			if !tt.noProfile {
				require.NoError(t, os.MkdirAll(filepath.Join(profiles, "xena-display.42"), 0o700))
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tt.fake.cancel = cancel
			shower := &fakeShower{err: tt.notifyErr}
			var out bytes.Buffer
			deps := displayDeps{
				start:    tt.fake.start,
				run:      tt.fake.run,
				desktop:  shower,
				out:      &out,
				logger:   slog.New(slog.DiscardHandler),
				profiles: profiles,
				timeout:  20 * time.Millisecond,
				poll:     time.Millisecond,
			}

			// when
			err := runDisplay(ctx, deps, stateDir, sshConfig)

			// then
			if tt.noProfile {
				require.EqualError(t, err, tt.wantErr)
				require.Nil(t, tt.fake.started)
				require.Nil(t, tt.fake.ran)
				require.False(t, tt.fake.stopped)
				require.Empty(t, out.String())
				require.Empty(t, shower.shown)
				require.NoDirExists(t, filepath.Dir(local))

				return
			}

			info, statErr := os.Stat(filepath.Dir(local))
			require.NoError(t, statErr)
			require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
			require.Equal(t, tt.wantStopped, tt.fake.stopped)

			require.Equal(t, "touch your YubiKey to open the VM display\n", out.String())
			require.Equal(t, []string{"Touch your YubiKey: to open the VM display"}, shower.shown)
			require.Equal(t, []bool{true}, shower.critical)
			require.Equal(t, "ssh", tt.fake.started[0])
			require.Contains(t, tt.fake.started, sshConfig)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if !tt.wantRan {
				require.Nil(t, tt.fake.ran)
				return
			}

			require.Equal(t, "/usr/bin/aa-exec", tt.fake.ran[0])
			require.Equal(t, []string{"-p", "xena-display", "/usr/bin/xtigervncviewer"}, tt.fake.ran[1:4])
			require.Equal(t, local, tt.fake.ran[len(tt.fake.ran)-1])
			require.True(t, tt.fake.sockAtRun)
		})
	}
}

func TestDisplayProfileLoaded(t *testing.T) {
	tests := []struct {
		name    string
		missing bool
		loaded  []string
		want    bool
	}{
		{
			name:   "happy path - loaded beside other profiles",
			loaded: []string{"xena-display.42", "xena-vault.339"},
			want:   true,
		},
		{
			name: "error - no profiles loaded",
		},
		{
			name:    "error - apparmor is off",
			missing: true,
		},
		{
			name:   "error - only other profiles loaded",
			loaded: []string{"xena-vault.339", "xena-display-old.7"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := t.TempDir()
			if tt.missing {
				dir = filepath.Join(dir, "missing")
			}

			for _, name := range tt.loaded {
				require.NoError(t, os.Mkdir(filepath.Join(dir, name), 0o700))
			}

			// when
			got := displayProfileLoaded(dir)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestStartDisplayCommand(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantExited bool
		wantErr    string
	}{
		{
			name:       "happy path - exit error is reported",
			args:       []string{"-c", "exit 3"},
			wantExited: true,
			wantErr:    "exit status 3",
		},
		{
			name: "happy path - stop ends a running command",
			args: []string{"-c", "sleep 60"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			ctx := context.Background()

			// when
			stop, exited, err := startDisplayCommand(ctx, "sh", tt.args...)

			// then
			require.NoError(t, err)

			if tt.wantExited {
				select {
				case exitErr := <-exited:
					require.EqualError(t, exitErr, tt.wantErr)
				case <-time.After(5 * time.Second):
					t.Fatal("command did not exit")
				}
			}

			stopped := make(chan struct{})
			go func() {
				stop()
				close(stopped)
			}()

			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("stop did not return")
			}
		})
	}
}
