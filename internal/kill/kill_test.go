package kill_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/kill"
)

const (
	probeToken      = "test-probe-token"
	jiraToken       = "test-jira-token"
	permissionsJSON = `{"checks":"read","contents":"write","metadata":"read","pull_requests":"write"}`
	tokenJSON       = `{"token":"` + probeToken + `","expires_at":"2026-10-24T13:00:00Z","permissions":` +
		permissionsJSON + `}`
	suspendedJSON   = `{"suspended_at":"2026-10-24T10:00:00Z"}`
	unsuspendedJSON = `{"suspended_at":null}`
)

var errExit = errors.New("exit status 1")

var manualLinks = []string{
	"https://id.atlassian.com/manage-profile/security/api-tokens",
	"https://admin.atlassian.com",
	"https://claude.ai/settings/account",
	"https://console.aws.amazon.com/iam/home#/roles",
	"https://console.cloud.google.com/iam-admin/serviceaccounts",
	"https://github.com/settings/installations",
	"Projects/Xena/Docs/Runbook.md",
}

type fakeServer struct {
	suspendStatus int
	probeStatus   int
	installation  string
	jiraStatus    int

	mu    sync.Mutex
	calls []string
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()

	switch r.Method + " " + r.URL.Path {
	case "POST /app/installations/42/access_tokens":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(tokenJSON))
	case "PUT /app/installations/42/suspended":
		w.WriteHeader(f.suspendStatus)
	case "GET /installation/repositories":
		w.WriteHeader(f.probeStatus)
	case "GET /app/installations/42":
		_, _ = w.Write([]byte(f.installation))
	case "DELETE /installation/token":
		w.WriteHeader(http.StatusNoContent)
	case "GET /rest/api/3/myself":
		user, pass, ok := r.BasicAuth()
		if !ok || user != "bot@example.com" || pass != jiraToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(f.jiraStatus)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type fakeCommand struct {
	fail  string
	calls []string
}

func (f *fakeCommand) Run(_ context.Context, name string, args ...string) error {
	call := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, call)
	if f.fail != "" && strings.HasPrefix(call, f.fail) {
		return errExit
	}

	return nil
}

func newKill(t *testing.T, srv *fakeServer, cmd *fakeCommand, out *bytes.Buffer) kill.Kill {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	ts := httptest.NewTLSServer(srv)
	t.Cleanup(ts.Close)

	return kill.Kill{
		Run:    cmd.Run,
		VMName: "xena-dev",
		App: github.App{
			ID:             1,
			InstallationID: 42,
			Key:            key,
			API:            ts.URL,
			HTTP:           ts.Client(),
		},
		Jira: kill.JiraBot{Site: ts.URL, Email: "bot@example.com", Token: jiraToken},
		HTTP: ts.Client(),
		Out:  out,
	}
}

func TestKill_Execute(t *testing.T) {
	allCommands := []string{
		"systemctl start xena-cut.service",
		"systemctl --user stop xena-tokend.service",
		"virsh --connect qemu:///system suspend xena-dev",
	}
	allCalls := []string{
		"POST /app/installations/42/access_tokens",
		"PUT /app/installations/42/suspended",
		"GET /installation/repositories",
		"GET /app/installations/42",
		"DELETE /installation/token",
		"GET /rest/api/3/myself",
	}

	tests := []struct {
		name          string
		failCommand   string
		suspendStatus int
		probeStatus   int
		installation  string
		wantErr       string
		wantOut       []string
	}{
		{
			name:          "happy path - every step runs",
			suspendStatus: http.StatusNoContent,
			probeStatus:   http.StatusUnauthorized,
			installation:  suspendedJSON,
			wantOut:       append([]string{"jira-bot-token: still accepted"}, manualLinks...),
		},
		{
			name:          "error - cut command fails",
			failCommand:   "systemctl start xena-cut.service",
			suspendStatus: http.StatusNoContent,
			probeStatus:   http.StatusUnauthorized,
			installation:  suspendedJSON,
			wantErr:       "cutting network",
			wantOut:       []string{"FAILED: cutting network"},
		},
		{
			name:          "error - suspend answers 500",
			suspendStatus: http.StatusInternalServerError,
			probeStatus:   http.StatusUnauthorized,
			installation:  suspendedJSON,
			wantErr:       "suspending installation: unexpected status: 500",
		},
		{
			name:          "error - probe token still accepted",
			suspendStatus: http.StatusNoContent,
			probeStatus:   http.StatusOK,
			installation:  suspendedJSON,
			wantErr:       "github token still accepted",
		},
		{
			name:          "error - installation not suspended",
			suspendStatus: http.StatusNoContent,
			probeStatus:   http.StatusUnauthorized,
			installation:  unsuspendedJSON,
			wantErr:       "installation not suspended",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			srv := &fakeServer{
				suspendStatus: tc.suspendStatus,
				probeStatus:   tc.probeStatus,
				installation:  tc.installation,
				jiraStatus:    http.StatusOK,
			}
			cmd := &fakeCommand{fail: tc.failCommand}
			var out bytes.Buffer
			k := newKill(t, srv, cmd, &out)

			// when
			err := k.Execute(context.Background())

			// then
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			}
			assert.Equal(t, allCommands, cmd.calls)
			assert.Equal(t, allCalls, srv.calls)
			for _, want := range tc.wantOut {
				assert.Contains(t, out.String(), want)
			}
			assert.NotContains(t, out.String(), probeToken)
			assert.NotContains(t, out.String(), jiraToken)
			if err != nil {
				assert.NotContains(t, err.Error(), probeToken)
				assert.NotContains(t, err.Error(), jiraToken)
			}
		})
	}
}

func TestKill_Verify(t *testing.T) {
	tests := []struct {
		name         string
		installation string
		jiraStatus   int
		wantErr      string
		wantOut      string
	}{
		{
			name:         "happy path - suspended and jira token rejected",
			installation: suspendedJSON,
			jiraStatus:   http.StatusUnauthorized,
			wantOut:      "jira-bot-token: rejected",
		},
		{
			name:         "error - jira token still accepted",
			installation: suspendedJSON,
			jiraStatus:   http.StatusOK,
			wantErr:      "jira bot token still accepted",
		},
		{
			name:         "error - installation not suspended",
			installation: unsuspendedJSON,
			jiraStatus:   http.StatusUnauthorized,
			wantErr:      "installation not suspended",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			srv := &fakeServer{installation: tc.installation, jiraStatus: tc.jiraStatus}
			cmd := &fakeCommand{}
			var out bytes.Buffer
			k := newKill(t, srv, cmd, &out)

			// when
			err := k.Verify(context.Background())

			// then
			if tc.wantErr == "" {
				require.NoError(t, err)
				assert.Contains(t, out.String(), tc.wantOut)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			}
			assert.Empty(t, cmd.calls)
			assert.Equal(t, []string{"GET /app/installations/42", "GET /rest/api/3/myself"}, srv.calls)
			assert.NotContains(t, out.String(), jiraToken)
		})
	}
}

func TestPrintManualSteps(t *testing.T) {
	// given
	var out bytes.Buffer

	// when
	kill.PrintManualSteps(&out)

	// then
	for _, link := range manualLinks {
		assert.Contains(t, out.String(), link)
	}
}
