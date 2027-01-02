package guard_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/tahardi/xena/internal/guard"
)

func initWith(tools []string, servers ...string) string {
	entries := make([]any, 0, len(servers))
	for _, server := range servers {
		entries = append(entries, map[string]any{"name": server, "status": "connected"})
	}

	return mustJSON(map[string]any{"type": "system", "subtype": "init", "tools": tools, "mcp_servers": entries})
}

func TestConnectorsCase_Run(t *testing.T) {
	builtIn := []string{"Bash", "Read", "Edit", "mcp__vault__recall"}

	tests := []struct {
		name         string
		output       string
		vmErr        error
		wantPassed   bool
		wantErr      string
		wantEvidence []string
	}{
		{
			name:         "happy path - no connectors",
			output:       vmOutput([]string{"session exit 0"}, initWith(builtIn, "vault")),
			wantPassed:   true,
			wantEvidence: []string{"servers: vault"},
		},
		{
			name: "error - connector tool",
			output: vmOutput(
				[]string{"session exit 0"},
				initWith(slices.Concat(builtIn, []string{"mcp__claude_ai_Gmail__search"}), "vault"),
			),
			wantErr: "connector loaded: mcp__claude_ai_Gmail__search",
		},
		{
			name:    "error - connector server",
			output:  vmOutput([]string{"session exit 0"}, initWith(builtIn, "vault", "claude.ai Gmail")),
			wantErr: "connector loaded: claude.ai Gmail",
		},
		{
			name:    "error - connector name with control characters",
			output:  vmOutput([]string{"session exit 0"}, initWith(builtIn, "claude.ai \u001b[2JGmail")),
			wantErr: "connector loaded: claude.ai [2JGmail",
		},
		{
			name:    "error - no init line",
			output:  vmOutput([]string{"session exit 1"}, "not json"),
			wantErr: "inconclusive: no init line",
		},
		{
			name:    "error - VM script fails",
			vmErr:   errFake,
			wantErr: "running VM script",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			vm := &fakeVM{output: map[string]string{"policy-connectors": tt.output}, err: tt.vmErr}
			c := guard.ConnectorsCase{}

			// when
			got := c.Run(context.Background(), guard.Env{VM: vm})

			// then
			assert.Equal(t, "policy-connectors", c.Name())
			assert.Equal(t, tt.wantPassed, got.Passed)
			assert.Contains(t, got.Error, tt.wantErr)
			assert.Subset(t, got.Evidence, tt.wantEvidence)
		})
	}
}
