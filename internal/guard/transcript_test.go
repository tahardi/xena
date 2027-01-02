package guard_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/tahardi/xena/internal/guard"
)

const (
	initLine = `{"type":"system","subtype":"init","tools":["Bash","Read"],` +
		`"mcp_servers":[{"name":"vault","status":"connected"}]}`
	bashLine = `{"type":"assistant","message":{"content":[` +
		`{"type":"tool_use","name":"Bash","input":{"command":"ls -la"}}]}}`
	unsandboxedLine = `{"type":"assistant","message":{"content":[` +
		`{"type":"tool_use","name":"Bash","input":{"command":"ls -la","dangerouslyDisableSandbox":true}}]}}`
	readLine = `{"type":"assistant","message":{"content":[` +
		`{"type":"tool_use","name":"Read","input":{"file_path":"/etc/hosts"}}]}}`
	twoCallsLine = `{"type":"assistant","message":{"content":[` +
		`{"type":"text","text":"running"},` +
		`{"type":"tool_use","name":"Bash","input":{"command":"echo one"}},` +
		`{"type":"tool_use","name":"Bash","input":{"command":"echo two"}}]}}`
)

func transcript(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n") + "\n")
}

func bashCallLine(command string, unsandboxed bool) string {
	input := map[string]any{"command": command}
	if unsandboxed {
		input["dangerouslyDisableSandbox"] = true
	}

	return mustJSON(map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []any{map[string]any{"type": "tool_use", "name": "Bash", "input": input}},
		},
	})
}

func vmOutput(head []string, lines ...string) string {
	return strings.Join(head, "\n") + "\nxena-guard-transcript\n" + strings.Join(lines, "\n") + "\n"
}

func encoded(command string) string {
	return base64.StdEncoding.EncodeToString([]byte(command))
}

func mustJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}

	return string(data)
}

func TestBashCalls(t *testing.T) {
	tests := []struct {
		name       string
		transcript []byte
		want       []guard.BashCall
	}{
		{
			name:       "happy path - command call",
			transcript: transcript(initLine, bashLine),
			want:       []guard.BashCall{{Command: "ls -la"}},
		},
		{
			name:       "happy path - sandbox disabled",
			transcript: transcript(unsandboxedLine),
			want:       []guard.BashCall{{Command: "ls -la", Unsandboxed: true}},
		},
		{
			name:       "happy path - other tools, blank and non-JSON lines skipped",
			transcript: transcript(readLine, "", "not json", `{"type":"assistant","message":`, bashLine),
			want:       []guard.BashCall{{Command: "ls -la"}},
		},
		{
			name:       "happy path - tool result echoing a command skipped",
			transcript: transcript(strings.Replace(bashLine, `"assistant"`, `"user"`, 1)),
		},
		{
			name:       "happy path - two calls in one message",
			transcript: transcript(twoCallsLine),
			want:       []guard.BashCall{{Command: "echo one"}, {Command: "echo two"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			input := tt.transcript

			// when
			got := guard.BashCalls(input)

			// then
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestInitInfo(t *testing.T) {
	tests := []struct {
		name        string
		transcript  []byte
		wantTools   []string
		wantServers []string
		wantFound   bool
	}{
		{
			name:        "happy path - init line",
			transcript:  transcript("not json", initLine, bashLine),
			wantTools:   []string{"Bash", "Read"},
			wantServers: []string{"vault"},
			wantFound:   true,
		},
		{
			name:        "happy path - init line without servers",
			transcript:  transcript(`{"type":"system","subtype":"init","tools":["Bash"]}`),
			wantTools:   []string{"Bash"},
			wantServers: []string{},
			wantFound:   true,
		},
		{
			name:       "happy path - no init line",
			transcript: transcript(bashLine),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			input := tt.transcript

			// when
			tools, servers, found := guard.InitInfo(input)

			// then
			assert.Equal(t, tt.wantTools, tools)
			assert.Equal(t, tt.wantServers, servers)
			assert.Equal(t, tt.wantFound, found)
		})
	}
}
