package main

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	ready      *bytes.Buffer
	readyAtRun string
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

	// #nosec G703 -- the fake stats a socket path the test itself created.
	_, err := os.Stat(args[len(args)-1])
	f.sockAtRun = err == nil
	f.readyAtRun = f.ready.String()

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
		readyFails  bool
		wantErr     string
		wantReady   string
		wantRan     bool
		wantStopped bool
	}{
		{
			name:        "happy path - socket appears and viewer exits",
			fake:        &fakeDisplay{makeSock: true},
			wantReady:   "xena: display ready\n",
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - stale socket is removed first",
			fake:        &fakeDisplay{makeSock: true},
			stale:       true,
			wantReady:   "xena: display ready\n",
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - viewer opens when the ready line cannot be written",
			fake:        &fakeDisplay{makeSock: true},
			readyFails:  true,
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - notification fails",
			fake:        &fakeDisplay{makeSock: true},
			notifyErr:   errFakeNotify,
			wantReady:   "xena: display ready\n",
			wantRan:     true,
			wantStopped: true,
		},
		{
			name:        "happy path - ctrl-c while the viewer is open",
			fake:        &fakeDisplay{makeSock: true, cancelRun: true, runErr: errFakeViewer},
			wantReady:   "xena: display ready\n",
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
			wantReady:   "xena: display ready\n",
			wantRan:     true,
			wantStopped: true,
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

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var readyBuf bytes.Buffer
			tt.fake.cancel = cancel
			tt.fake.ready = &readyBuf
			shower := &fakeShower{err: tt.notifyErr}
			var out bytes.Buffer
			var ready io.Writer = &readyBuf
			if tt.readyFails {
				ready = failingWriter{}
			}

			deps := displayDeps{
				start:   tt.fake.start,
				run:     tt.fake.run,
				desktop: shower,
				out:     &out,
				ready:   ready,
				logger:  slog.New(slog.DiscardHandler),
				timeout: 20 * time.Millisecond,
				poll:    time.Millisecond,
			}

			// when
			err := runDisplay(ctx, deps, stateDir, sshConfig)

			// then
			info, statErr := os.Stat(filepath.Dir(local))
			require.NoError(t, statErr)
			require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
			require.Equal(t, tt.wantStopped, tt.fake.stopped)

			require.Equal(t, "touch your YubiKey to open the VM display\n", out.String())
			require.Equal(t, tt.wantReady, readyBuf.String())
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

			require.Equal(t, "/usr/bin/xtigervncviewer", tt.fake.ran[0])
			require.Equal(t, local, tt.fake.ran[len(tt.fake.ran)-1])
			require.True(t, tt.fake.sockAtRun)
			require.Equal(t, tt.wantReady, tt.fake.readyAtRun)
		})
	}
}

func TestRunDisplayCommand(t *testing.T) {
	// given
	stdout := swapFile(t, &os.Stdout)
	stderr := swapFile(t, &os.Stderr)

	// when
	err := runDisplayCommand(context.Background(), "sh", "-c", "echo viewer-out; echo viewer-err >&2")

	// then
	require.NoError(t, err)

	gotStdout, err := os.ReadFile(stdout)
	require.NoError(t, err)
	require.Empty(t, string(gotStdout))

	gotStderr, err := os.ReadFile(stderr)
	require.NoError(t, err)
	require.Equal(t, "viewer-out\nviewer-err\n", string(gotStderr))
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
