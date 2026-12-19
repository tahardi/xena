package vmexec

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	testReplyLimit   = 1024
	testReplyTimeout = 10 * time.Second
)

var errExitStatus = errors.New("exit status 2")

type fakeExec struct {
	called bool
	name   string
	args   []string
	stdin  string
	limit  int64
	out    []byte
	err    error
}

func (f *fakeExec) run(_ context.Context, stdin io.Reader, limit int64, name string, args ...string) ([]byte, error) {
	f.called = true
	f.limit = limit
	f.name = name
	f.args = args

	if stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}
		f.stdin = string(b)
	}

	return f.out, f.err
}

func TestSSH_Run(t *testing.T) {
	tests := []struct {
		name       string
		verb       string
		args       []string
		stdin      io.Reader
		fakeOut    []byte
		fakeErr    error
		want       []byte
		wantArgs   []string
		wantSuffix []string
		wantStdin  string
		wantErr    error
		wantErrMsg string
	}{
		{
			name:    "happy path - health",
			verb:    "health",
			fakeOut: []byte("ok\n"),
			want:    []byte("ok\n"),
			wantArgs: []string{
				"-T",
				"-F", "/dev/null",
				"-i", "/k/automation_ed25519",
				"-o", "BatchMode=yes",
				"-o", "IdentitiesOnly=yes",
				"-o", "UserKnownHostsFile=/k/known_hosts",
				"-o", "StrictHostKeyChecking=yes",
				"-o", "ForwardX11=no",
				"-o", "ForwardAgent=no",
				"dev@192.168.150.10",
				"health",
			},
		},
		{
			name:       "happy path - token-put passes stdin",
			verb:       "token-put",
			stdin:      strings.NewReader("tok-fake-1"),
			wantSuffix: []string{"token-put"},
			wantStdin:  "tok-fake-1",
		},
		{
			name:       "happy path - secret-put with name",
			verb:       "secret-put",
			args:       []string{"jira-token"},
			wantSuffix: []string{"secret-put", "jira-token"},
		},
		{
			name:       "happy path - repo-clone with repo name",
			verb:       "repo-clone",
			args:       []string{"tahardi/My.Repo_2"},
			wantSuffix: []string{"repo-clone", "tahardi/My.Repo_2"},
		},
		{
			name:    "error - repo-clone other owner",
			verb:    "repo-clone",
			args:    []string{"other/repo"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - repo-clone with space",
			verb:    "repo-clone",
			args:    []string{"tahardi/x y"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - repo-clone with semicolon",
			verb:    "repo-clone",
			args:    []string{"tahardi/x;id"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - repo name for another verb",
			verb:    "secret-put",
			args:    []string{"tahardi/xena"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - verb shaped like a repo",
			verb:    "tahardi/xena",
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - verb with shell characters",
			verb:    "health;id",
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - argument with path",
			verb:    "guard",
			args:    []string{"../x"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - bad second argument",
			verb:    "secret-put",
			args:    []string{"jira-token", "jira token"},
			wantErr: ErrInvalidArgument,
		},
		{
			name:    "error - empty verb",
			verb:    "",
			wantErr: ErrInvalidArgument,
		},
		{
			name:       "error - ssh fails",
			verb:       "health",
			fakeErr:    errExitStatus,
			wantErrMsg: "running health in vm: exit status 2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := &fakeExec{out: tt.fakeOut, err: tt.fakeErr}
			s := NewSSH("/k/automation_ed25519", "/k/known_hosts", "dev", "192.168.150.10")
			s.run = fake.run

			// when
			got, err := s.Run(context.Background(), tt.verb, tt.args, tt.stdin)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.False(t, fake.called)
				return
			}

			if tt.wantErrMsg != "" {
				require.EqualError(t, err, tt.wantErrMsg)
				require.ErrorIs(t, err, errExitStatus)
				require.Nil(t, got)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, "ssh", fake.name)
			require.Equal(t, int64(maxReplyBytes), fake.limit)
			require.Equal(t, tt.wantStdin, fake.stdin)

			if tt.wantArgs != nil {
				require.Equal(t, tt.wantArgs, fake.args)
			}

			if tt.wantSuffix != nil {
				require.Equal(t, tt.wantSuffix, fake.args[len(fake.args)-len(tt.wantSuffix):])
			}
		})
	}
}

func TestRunCommand(t *testing.T) {
	t.Run("happy path - passes stdin", func(t *testing.T) {
		// given
		stdin := strings.NewReader("tok-fake-1")

		// when
		out, err := runCommand(context.Background(), stdin, maxReplyBytes, "sh", "-c", "cat")

		// then
		require.NoError(t, err)
		require.Equal(t, "tok-fake-1", string(out))
	})

	t.Run("error - drops stderr", func(t *testing.T) {
		// given
		script := "echo leaked-detail >&2; exit 2"

		// when
		_, err := runCommand(context.Background(), nil, maxReplyBytes, "sh", "-c", script)

		// then
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		require.Empty(t, exitErr.Stderr)
		require.NotContains(t, err.Error(), "leaked-detail")
	})

	t.Run("happy path - reply under the limit", func(t *testing.T) {
		// given
		script := "printf 0123456789abcdef"

		// when
		out, err := runCommand(context.Background(), nil, testReplyLimit, "sh", "-c", script)

		// then
		require.NoError(t, err)
		require.Equal(t, "0123456789abcdef", string(out))
	})

	t.Run("error - reply over the limit", func(t *testing.T) {
		// given
		script := "cat /dev/zero"
		ctx, cancel := context.WithTimeout(context.Background(), testReplyTimeout)
		defer cancel()

		// when
		out, err := runCommand(ctx, nil, testReplyLimit, "sh", "-c", script)

		// then
		require.ErrorIs(t, err, ErrReplyTooLarge)
		require.Nil(t, out)
		require.NoError(t, ctx.Err())
	})
}
