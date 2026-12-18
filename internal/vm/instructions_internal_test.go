package vm

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/config"
)

const (
	betaCommit       = "0123456789abcdef0123456789abcdef01234567"
	wantBetaTest     = "exec /usr/bin/test -d /usr/local/share/dotclaude-beta/.git"
	wantBetaClone    = "exec /usr/bin/git clone https://github.com/tahardi/dotclaude /usr/local/share/dotclaude-beta"
	wantBetaFetch    = "exec /usr/bin/git -C /usr/local/share/dotclaude-beta fetch origin"
	wantBetaCheckout = "exec /usr/bin/git -C /usr/local/share/dotclaude-beta checkout --detach " + betaCommit
	wantBetaInstall  = "exec /usr/local/share/dotclaude/install.sh vm-instructions /usr/local/share/dotclaude-beta"
)

func TestMachine_InstallInstructions(t *testing.T) {
	tests := []struct {
		name          string
		commit        string
		state         string
		cut           bool
		responses     []response
		wantCalls     []string
		wantEnv       bool
		wantOut       string
		wantErr       error
		wantErrPrefix string
		wantErrText   string
	}{
		{
			name:      "happy path - first beta install",
			commit:    betaCommit,
			state:     StateRunning,
			responses: softwareResponses(execExits(1, ""), execExitsZero, execExitsZero, execExitsZero, execExitsZero),
			wantCalls: []string{
				"guest-info",
				wantBetaTest,
				wantBetaClone,
				wantBetaFetch,
				wantBetaCheckout,
				wantBetaInstall,
			},
			wantEnv: true,
			wantOut: "installed instructions " + betaCommit + "\n",
		},
		{
			name:      "happy path - beta copy exists",
			commit:    betaCommit,
			state:     StateRunning,
			responses: softwareResponses(execExitsZero, execExitsZero, execExitsZero, execExitsZero),
			wantCalls: []string{"guest-info", wantBetaTest, wantBetaFetch, wantBetaCheckout, wantBetaInstall},
			wantEnv:   true,
			wantOut:   "installed instructions " + betaCommit + "\n",
		},
		{
			name:      "happy path - main",
			commit:    "main",
			state:     StateRunning,
			responses: softwareResponses(execExitsZero),
			wantCalls: []string{"guest-info", wantInstall},
			wantEnv:   true,
			wantOut:   "installed main instructions\n",
		},
		{
			name:          "error - bad commit abc",
			commit:        "abc",
			state:         StateRunning,
			wantErr:       errInvalidCommit,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - bad commit uppercase hex",
			commit:        strings.ToUpper(betaCommit),
			state:         StateRunning,
			wantErr:       errInvalidCommit,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - bad commit branch name",
			commit:        "origin/beta",
			state:         StateRunning,
			wantErr:       errInvalidCommit,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - bad commit option",
			commit:        "--upload-pack=x",
			state:         StateRunning,
			wantErr:       errInvalidCommit,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - network cut",
			commit:        betaCommit,
			state:         StateRunning,
			cut:           true,
			wantErr:       ErrCut,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - vm off",
			commit:        betaCommit,
			state:         "shut off",
			wantErr:       ErrNotRunning,
			wantErrPrefix: "installing instructions: ",
		},
		{
			name:          "error - guest-exec disabled",
			commit:        betaCommit,
			state:         StateRunning,
			responses:     []response{{Match: agentCall(infoCall), Out: guestInfo("guest-exec", "")}},
			wantCalls:     []string{"guest-info"},
			wantErr:       errGuestCommandDisabled,
			wantErrPrefix: "installing instructions: checking guest agent: ",
		},
		{
			name:          "error - clone fails",
			commit:        betaCommit,
			state:         StateRunning,
			responses:     softwareResponses(execExits(1, ""), execExits(128, "fatal: unable to access")),
			wantCalls:     []string{"guest-info", wantBetaTest, wantBetaClone},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "installing instructions: running /usr/bin/git in vm: ",
			wantErrText:   "fatal: unable to access",
		},
		{
			name:   "error - beta check unreachable",
			commit: betaCommit,
			state:  StateRunning,
			responses: []response{
				{Match: agentCall(infoCall), Out: guestInfo("", "")},
				{Match: agentCall(`{"execute":"guest-exec",`), Err: errAgentGone},
			},
			wantCalls:     []string{"guest-info", wantBetaTest},
			wantErr:       errAgentGone,
			wantErrPrefix: "installing instructions: running /usr/bin/test in vm: ",
		},
		{
			name:          "error - main install fails",
			commit:        "main",
			state:         StateRunning,
			responses:     softwareResponses(execExits(1, "cp: cannot stat skills")),
			wantCalls:     []string{"guest-info", wantInstall},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "installing instructions: running /usr/local/share/dotclaude/install.sh in vm: ",
			wantErrText:   "cp: cannot stat skills",
		},
		{
			name:   "error - checkout fails",
			commit: betaCommit,
			state:  StateRunning,
			responses: softwareResponses(
				execExitsZero,
				execExitsZero,
				execExits(128, "fatal: reference is not a tree"),
			),
			wantCalls:     []string{"guest-info", wantBetaTest, wantBetaFetch, wantBetaCheckout},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "installing instructions: running /usr/bin/git in vm: ",
		},
		{
			name:   "error - install fails",
			commit: betaCommit,
			state:  StateRunning,
			responses: softwareResponses(
				execExitsZero,
				execExitsZero,
				execExitsZero,
				execExits(2, "copying skills\nusage: install.sh desktop|vm"),
			),
			wantCalls:     []string{"guest-info", wantBetaTest, wantBetaFetch, wantBetaCheckout, wantBetaInstall},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "installing instructions: running /usr/local/share/dotclaude/install.sh in vm: ",
			wantErrText:   "usage: install.sh desktop|vm",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeExec(t, append([]response{{Match: stateCall, Out: tt.state + "\n"}}, tt.responses...))
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})

			if tt.cut {
				require.NoError(t, os.WriteFile(config.CutMarker(), nil, 0o600))
			}

			var out bytes.Buffer

			// when
			err := m.InstallInstructions(context.Background(), tt.commit, &out)

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			if tt.wantErrText != "" {
				require.ErrorContains(t, err, tt.wantErrText)
			}

			require.Equal(t, tt.wantOut, out.String())
			calls := summarize(t, fake.lines())
			require.Equal(t, tt.wantCalls, calls)

			for _, call := range calls {
				require.False(t, strings.HasPrefix(call, "exec "+betaDotclaudeDir+"/"), call)
			}

			if !tt.wantEnv {
				return
			}

			for call, env := range execEnvs(t, fake.lines()) {
				require.Subset(t, env, wantRootEnv, call)
			}
		})
	}
}
