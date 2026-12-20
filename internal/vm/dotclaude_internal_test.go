package vm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	lsRemoteCall  = "git ls-remote https://github.com/tahardi/dotclaude refs/heads/main"
	dotclaudeMain = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

var errLsRemote = errors.New("could not resolve host: github.com")

func lsRemoteResponse(sha string, err error) response {
	return response{Match: lsRemoteCall, Out: sha + "\trefs/heads/main\n", Err: err}
}

func TestMachine_resolveDotclaude(t *testing.T) {
	sha := strings.Repeat("b", 40)

	tests := []struct {
		name          string
		resp          response
		want          string
		wantErr       error
		wantErrPrefix string
	}{
		{
			name: "happy path - main head",
			resp: lsRemoteResponse(sha, nil),
			want: sha,
		},
		{
			name:          "error - ls-remote fails",
			resp:          lsRemoteResponse("", errLsRemote),
			wantErr:       errLsRemote,
			wantErrPrefix: "resolving dotclaude main: ",
		},
		{
			name:          "error - empty output",
			resp:          response{Match: lsRemoteCall},
			wantErr:       errNotCommit,
			wantErrPrefix: `resolving dotclaude main: got "", want a 40-character commit`,
		},
		{
			name:          "error - short sha",
			resp:          lsRemoteResponse("abc123", nil),
			wantErr:       errNotCommit,
			wantErrPrefix: `resolving dotclaude main: got "abc123", want a 40-character commit`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeExec(t, []response{tt.resp})
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})
			before := m.config.DotclaudeRef

			// when
			err := m.resolveDotclaude(context.Background())

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			require.Equal(t, []string{lsRemoteCall}, fake.lines())

			if tt.want == "" {
				require.Equal(t, before, m.config.DotclaudeRef)
				return
			}

			require.Equal(t, tt.want, m.config.DotclaudeRef)
		})
	}
}
