package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var (
	errFakeSSH    = errors.New("no ssh")
	errFakeViewer = errors.New("exit status 1")
)

type fakeDisplay struct {
	startErr  error
	makeSock  bool
	runErr    error
	started   []string
	ran       []string
	stopped   bool
	sockAtRun bool
}

func (f *fakeDisplay) deps(timeout time.Duration) displayDeps {
	return displayDeps{
		start: func(_ context.Context, name string, args ...string) (func(), error) {
			f.started = append([]string{name}, args...)
			if f.startErr != nil {
				return nil, f.startErr
			}

			if f.makeSock {
				local := args[len(args)-2]
				local = local[:len(local)-len(":/run/xena-display/vnc.sock")]
				if err := os.WriteFile(local, nil, 0o600); err != nil {
					return nil, err
				}
			}

			return func() { f.stopped = true }, nil
		},
		run: func(_ context.Context, name string, args ...string) error {
			f.ran = append([]string{name}, args...)
			_, err := os.Stat(args[len(args)-1])
			f.sockAtRun = err == nil
			return f.runErr
		},
		timeout: timeout,
		poll:    time.Millisecond,
	}
}

func TestRunDisplay(t *testing.T) {
	tests := []struct {
		name        string
		fake        *fakeDisplay
		stale       bool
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
			name:    "error - ssh fails to start",
			fake:    &fakeDisplay{startErr: errFakeSSH},
			wantErr: "starting ssh forward: no ssh",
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

			// when
			err := runDisplay(context.Background(), tt.fake.deps(20*time.Millisecond), stateDir, sshConfig)

			// then
			info, statErr := os.Stat(filepath.Dir(local))
			require.NoError(t, statErr)
			require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
			require.Equal(t, tt.wantStopped, tt.fake.stopped)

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

			require.Equal(t, "vncviewer", tt.fake.ran[0])
			require.Equal(t, local, tt.fake.ran[len(tt.fake.ran)-1])
			require.True(t, tt.fake.sockAtRun)
		})
	}
}
