package audit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vmexec"
)

func TestVMDotclaude_Run(t *testing.T) {
	const lsRemote = "git ls-remote https://github.com/tahardi/dotclaude refs/heads/main"
	main := strings.Repeat("a", 40)
	old := strings.Repeat("b", 40)
	other := strings.Repeat("c", 40)
	healthy := fakeResult{out: "ok\n"}
	mainReply := fakeResult{out: main + "\trefs/heads/main\n"}
	vmAt := func(commit string) fakeVM {
		return fakeVM{"health": healthy, "guard dotclaude-commit": {out: commit + "\n"}}
	}

	tests := []struct {
		name     string
		vm       vmexec.Runner
		recorded string
		remote   fakeResult
		want     []string
		messages []string
		fix      string
		wantErr  error
		errText  string
	}{
		{
			name:     "happy path - vm matches the record and main",
			vm:       vmAt(main),
			recorded: main,
			remote:   mainReply,
			want:     []string{},
		},
		{
			name:   "happy path - record not written yet",
			vm:     vmAt(main),
			remote: mainReply,
			want:   []string{},
		},
		{
			name:     "error - no record and vm behind main",
			vm:       vmAt(old),
			remote:   mainReply,
			want:     []string{logs.SeverityMedium},
			messages: []string{old, main},
			fix:      "xena vm update",
		},
		{
			name:     "error - vm differs from the record",
			vm:       vmAt(other),
			recorded: old,
			remote:   mainReply,
			want:     []string{logs.SeverityHigh},
			messages: []string{other, old},
			fix:      "rebuild",
		},
		{
			name:     "error - vm behind main",
			vm:       vmAt(old),
			recorded: old,
			remote:   mainReply,
			want:     []string{logs.SeverityMedium},
			messages: []string{old, main},
			fix:      "xena vm update",
		},
		{
			name:     "error - no commit recorded in the vm",
			vm:       fakeVM{"health": healthy, "guard dotclaude-commit": {err: errBroken}},
			recorded: main,
			remote:   mainReply,
			want:     []string{logs.SeverityHigh},
			messages: []string{"records no dotclaude commit"},
		},
		{
			name:     "error - not a commit id",
			vm:       vmAt("main"),
			recorded: main,
			remote:   mainReply,
			want:     []string{logs.SeverityHigh},
			messages: []string{"not a commit id"},
		},
		{
			name:     "happy path - vm down",
			vm:       fakeVM{"health": {err: errBroken}},
			recorded: main,
			wantErr:  ErrSkipped,
			errText:  "reading the vm's dotclaude commit",
		},
		{
			name:     "happy path - no vm runner",
			recorded: main,
			wantErr:  ErrSkipped,
			errText:  "reading the vm's dotclaude commit",
		},
		{
			name:     "error - ls-remote fails",
			vm:       vmAt(main),
			recorded: main,
			remote:   fakeResult{err: errBroken},
			errText:  "resolving dotclaude main",
		},
		{
			name:     "error - ls-remote not a commit",
			vm:       vmAt(main),
			recorded: main,
			remote:   fakeResult{out: "\n"},
			errText:  "resolving dotclaude main",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			check := NewVMDotclaude(fakeCommander{lsRemote: tt.remote}, tt.vm, tt.recorded)

			// when
			findings, err := check.Run(t.Context())

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NotErrorIs(t, err, ErrSkipped)
			}
			if tt.errText != "" {
				require.ErrorContains(t, err, tt.errText)
			}
			if tt.wantErr == nil && tt.errText == "" {
				require.NoError(t, err)
			}

			require.Equal(t, "vm-dotclaude", check.Name())
			if tt.want != nil {
				require.Equal(t, tt.want, severities(findings))
			}
			for _, m := range tt.messages {
				require.Contains(t, findings[0].Message, m)
			}
			if tt.fix != "" {
				require.Contains(t, findings[0].Fix, tt.fix)
			}
		})
	}
}
