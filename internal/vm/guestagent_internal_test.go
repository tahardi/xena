package vm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	writeOpen     = `{"execute":"guest-file-open","arguments":{"path":"/run/x","mode":"w"}}`
	writeCall     = `{"execute":"guest-file-write","arguments":{"handle":7,`
	writeClose    = `{"execute":"guest-file-close","arguments":{"handle":7}}`
	execCall      = `{"execute":"guest-exec","arguments":{"path":"/usr/bin/true"`
	execStatus    = `{"execute":"guest-exec-status","arguments":{"pid":42}}`
	execStarted   = `{"return":{"pid":42}}`
	execRunning   = `{"return":{"exited":false}}`
	execExitsZero = `{"return":{"exited":true,"exitcode":0}}`
	infoCall      = `{"execute":"guest-info"}`
)

func guestInfo(disabled, missing string) string {
	type command struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}

	commands := []command{{Name: "guest-ping", Enabled: true}}
	for _, name := range guestUpdateCommands {
		if name == missing {
			continue
		}

		commands = append(commands, command{Name: name, Enabled: name != disabled})
	}

	out, err := json.Marshal(map[string]any{
		"return": map[string]any{"version": "8.2.2", "supported_commands": commands},
	})
	if err != nil {
		panic(err)
	}

	return string(out)
}

func execExits(code int, stderr string) string {
	out, err := json.Marshal(map[string]any{
		"return": map[string]any{
			"exited":   true,
			"exitcode": code,
			"err-data": base64.StdEncoding.EncodeToString([]byte(stderr)),
		},
	})
	if err != nil {
		panic(err)
	}

	return string(out)
}

func execExitsStdout(code int, stdout string) string {
	out, err := json.Marshal(map[string]any{
		"return": map[string]any{
			"exited":   true,
			"exitcode": code,
			"out-data": base64.StdEncoding.EncodeToString([]byte(stdout)),
		},
	})
	if err != nil {
		panic(err)
	}

	return string(out)
}

func writtenChunks(t *testing.T, fake *fakeExec) [][]byte {
	t.Helper()

	var chunks [][]byte
	for _, line := range fake.lines() {
		if !strings.HasPrefix(line, agentCall(writeCall)) {
			continue
		}

		var command struct {
			Arguments struct {
				// The guest agent protocol names this field buf-b64.
				BufB64 string `json:"buf-b64"` //nolint:tagliatelle
			} `json:"arguments"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, agentCall(""))), &command))

		chunk, err := base64.StdEncoding.DecodeString(command.Arguments.BufB64)
		require.NoError(t, err)
		chunks = append(chunks, chunk)
	}

	return chunks
}

func TestMachine_writeGuestFile(t *testing.T) {
	big := strings.Repeat("a", 48<<10) + "b"

	tests := []struct {
		name          string
		content       string
		responses     []response
		wantCalls     []string
		wantChunks    []string
		wantErrPrefix string
	}{
		{
			name:    "happy path - one chunk",
			content: "hello\n",
			responses: []response{
				{Match: agentCall(writeOpen), Out: `{"return":7}`},
				{Match: agentCall(writeCall), Out: `{"return":{"count":6,"eof":false}}`},
				{Match: agentCall(writeClose), Out: `{"return":{}}`},
			},
			wantCalls: []string{
				agentCall(writeOpen),
				agentCall(writeCall + `"buf-b64":"aGVsbG8K"}}`),
				agentCall(writeClose),
			},
			wantChunks: []string{"hello\n"},
		},
		{
			name:    "happy path - two chunks",
			content: big,
			responses: []response{
				{Match: agentCall(writeOpen), Out: `{"return":7}`},
				{Match: agentCall(writeCall), Out: `{"return":{"count":49152,"eof":false}}`},
				{Match: agentCall(writeCall), Out: `{"return":{"count":1,"eof":false}}`},
				{Match: agentCall(writeClose), Out: `{"return":{}}`},
			},
			wantChunks: []string{big[:48<<10], "b"},
		},
		{
			name:    "happy path - empty content",
			content: "",
			responses: []response{
				{Match: agentCall(writeOpen), Out: `{"return":7}`},
				{Match: agentCall(writeClose), Out: `{"return":{}}`},
			},
			wantCalls: []string{agentCall(writeOpen), agentCall(writeClose)},
		},
		{
			name:    "error - close fails",
			content: "hello\n",
			responses: []response{
				{Match: agentCall(writeOpen), Out: `{"return":7}`},
				{Match: agentCall(writeCall), Out: `{"return":{"count":6,"eof":false}}`},
				{Match: agentCall(writeClose), Err: errFake},
			},
			wantCalls: []string{
				agentCall(writeOpen),
				agentCall(writeCall + `"buf-b64":"aGVsbG8K"}}`),
				agentCall(writeClose),
			},
			wantErrPrefix: "writing /run/x in vm: ",
		},
		{
			name:          "error - open fails",
			content:       "hello\n",
			responses:     []response{{Match: agentCall(writeOpen), Err: errFake}},
			wantCalls:     []string{agentCall(writeOpen)},
			wantErrPrefix: "opening /run/x in vm: ",
		},
		{
			name:    "error - write fails",
			content: "hello\n",
			responses: []response{
				{Match: agentCall(writeOpen), Out: `{"return":7}`},
				{Match: agentCall(writeCall), Err: errFake},
				{Match: agentCall(writeClose), Out: `{"return":{}}`},
			},
			wantCalls: []string{
				agentCall(writeOpen),
				agentCall(writeCall + `"buf-b64":"aGVsbG8K"}}`),
				agentCall(writeClose),
			},
			wantErrPrefix: "writing /run/x in vm: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeExec(t, tt.responses)
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})

			// when
			err := m.writeGuestFile(context.Background(), "/run/x", []byte(tt.content))

			// then
			requireErr(t, err, nil, tt.wantErrPrefix)
			if tt.wantErrPrefix != "" {
				require.ErrorIs(t, err, errFake)
			}

			if tt.wantCalls != nil {
				require.Equal(t, tt.wantCalls, fake.lines())
			}

			if tt.wantChunks != nil {
				var got []string
				for _, chunk := range writtenChunks(t, fake) {
					got = append(got, string(chunk))
				}
				require.Equal(t, tt.wantChunks, got)
				require.Equal(t, agentCall(writeClose), fake.lines()[len(fake.lines())-1])
			}
		})
	}
}

const npmNotFound = "npm error code ETARGET\n" +
	"npm error notarget No matching version found for @anthropic-ai/claude-code@2.1.320.\n" +
	"npm error A complete log of this run can be found in: /root/.npm/_logs/2026-12-18T18_27_29_184Z-debug-0.log\n"

func TestMachine_guestExec(t *testing.T) {
	tests := []struct {
		name          string
		responses     []response
		wantStatus    int
		wantErr       error
		wantContains  string
		wantErrPrefix string
	}{
		{
			name: "happy path - exits zero",
			responses: []response{
				{Match: agentCall(execCall), Out: execStarted},
				{Match: agentCall(execStatus), Out: execExitsZero},
			},
			wantStatus: 1,
		},
		{
			name: "happy path - exits on second poll",
			responses: []response{
				{Match: agentCall(execCall), Out: execStarted},
				{Match: agentCall(execStatus), Out: execRunning},
				{Match: agentCall(execStatus), Out: execExitsZero},
			},
			wantStatus: 2,
		},
		{
			name: "error - non-zero exit",
			responses: []response{
				{Match: agentCall(execCall), Out: execStarted},
				{Match: agentCall(execStatus), Out: execExits(1, "first line\nlast line\n")},
			},
			wantStatus:    1,
			wantErr:       errGuestExecFailed,
			wantContains:  "exit 1: last line",
			wantErrPrefix: "running /usr/bin/true in vm: ",
		},
		{
			name: "error - npm failure names the cause, not the log file",
			responses: []response{
				{Match: agentCall(execCall), Out: execStarted},
				{Match: agentCall(execStatus), Out: execExits(1, npmNotFound)},
			},
			wantStatus: 1,
			wantErr:    errGuestExecFailed,
			wantContains: "exit 1: npm error code ETARGET; " +
				"npm error notarget No matching version found for @anthropic-ai/claude-code@2.1.320.",
			wantErrPrefix: "running /usr/bin/true in vm: ",
		},
		{
			name: "error - non-zero exit with only stdout",
			responses: []response{
				{Match: agentCall(execCall), Out: execStarted},
				{Match: agentCall(execStatus), Out: execExitsStdout(2, "out first\nout last\n")},
			},
			wantStatus:    1,
			wantErr:       errGuestExecFailed,
			wantContains:  "exit 2: out last",
			wantErrPrefix: "running /usr/bin/true in vm: ",
		},
		{
			name: "error - start fails",
			responses: []response{
				{Match: agentCall(execCall), Err: errFake},
			},
			wantErr:       errFake,
			wantErrPrefix: "running /usr/bin/true in vm: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeExec(t, tt.responses)
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})

			// when
			err := m.guestExec(context.Background(), []string{"LANG=C"}, "/usr/bin/true", "-a", "b c")

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)
			if tt.wantContains != "" {
				require.Contains(t, err.Error(), tt.wantContains)
			}

			require.Equal(
				t,
				agentCall(execCall+`,"arg":["-a","b c"],"env":["LANG=C"],"capture-output":true}}`),
				fake.lines()[0],
			)

			statuses := 0
			for _, line := range fake.lines() {
				if line == agentCall(execStatus) {
					statuses++
				}
			}
			require.Equal(t, tt.wantStatus, statuses)
		})
	}

	t.Run("happy path - checks again within a second when the build poll is slow", func(t *testing.T) {
		// given
		fake := newFakeExec(t, []response{
			{Match: agentCall(execCall), Out: execStarted},
			{Match: agentCall(execStatus), Out: execRunning},
			{Match: agentCall(execStatus), Out: execExitsZero},
		})
		m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})
		m.pollEvery = time.Hour

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// when
		err := m.guestExec(ctx, nil, "/usr/bin/true")

		// then
		require.NoError(t, err)
	})

	t.Run("error - never exits", func(t *testing.T) {
		// given
		checks := guestExecQuickChecks + guestExecAttempts
		responses := make([]response, 0, checks+1)
		responses = append(responses, response{Match: agentCall(execCall), Out: execStarted})
		for range checks {
			responses = append(responses, response{Match: agentCall(execStatus), Out: execRunning})
		}
		fake := newFakeExec(t, responses)
		m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})

		// when
		err := m.guestExec(context.Background(), nil, "/usr/bin/true")

		// then
		require.ErrorIs(t, err, ErrTimeout)
		require.Len(t, fake.lines(), checks+1)
	})
}

func TestMachine_checkGuestAgent(t *testing.T) {
	tests := []struct {
		name         string
		responses    []response
		wantErr      error
		wantContains string
	}{
		{
			name:      "happy path - all enabled",
			responses: []response{{Match: agentCall(infoCall), Out: guestInfo("", "")}},
		},
		{
			name:         "error - guest-exec disabled",
			responses:    []response{{Match: agentCall(infoCall), Out: guestInfo("guest-exec", "")}},
			wantErr:      errGuestCommandDisabled,
			wantContains: ": guest-exec",
		},
		{
			name:         "error - guest-file-write missing",
			responses:    []response{{Match: agentCall(infoCall), Out: guestInfo("", "guest-file-write")}},
			wantErr:      errGuestCommandDisabled,
			wantContains: ": guest-file-write",
		},
		{
			name:      "error - agent fails",
			responses: []response{{Match: agentCall(infoCall), Err: errFake}},
			wantErr:   errFake,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeExec(t, tt.responses)
			m := newTestMachine(t, fake, &fakeSecrets{}, &fakeRotator{})

			// when
			err := m.checkGuestAgent(context.Background())

			// then
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}

			requireErr(t, err, tt.wantErr, "checking guest agent: ")
			require.Contains(t, err.Error(), tt.wantContains)
		})
	}
}
