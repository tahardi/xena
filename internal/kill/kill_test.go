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

	precheck  = "GET /app/installations/42"
	mint      = "POST /app/installations/42/access_tokens"
	suspend   = "PUT /app/installations/42/suspended"
	probe     = "GET /installation/repositories"
	check     = "GET /app/installations/42"
	revoke    = "DELETE /installation/token"
	jiraCheck = "GET /rest/api/3/myself"
)

var (
	errExit    = errors.New("exit status 1")
	errSecrets = errors.New("reading secrets: no touch")

	manualLinks = []string{
		"https://id.atlassian.com/manage-profile/security/api-tokens",
		"https://admin.atlassian.com",
		"https://claude.ai/settings/account",
		"https://console.aws.amazon.com/iam/home#/roles",
		"https://console.cloud.google.com/iam-admin/serviceaccounts",
		"https://github.com/settings/installations",
		"Projects/Xena/Docs/Runbook.md",
	}
	allCommands = []string{
		"systemctl start xena-cut.service",
		"systemctl --user stop xena-tokend.service",
		"virsh --connect qemu:///system suspend xena-dev",
	}
)

type fakeServer struct {
	mintStatus    int
	suspendStatus int
	ignoreSuspend bool
	failPrecheck  bool
	probeStatus   int
	jiraStatus    int

	mu        sync.Mutex
	suspended bool
	calls     []string
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, r.Method+" "+r.URL.Path)

	switch r.Method + " " + r.URL.Path {
	case mint:
		f.mintToken(w)
	case suspend:
		w.WriteHeader(f.suspendStatus)
		f.suspended = f.suspended || (f.suspendStatus == http.StatusNoContent && !f.ignoreSuspend)
	case probe:
		w.WriteHeader(f.probeStatus)
	case check:
		if f.failPrecheck {
			f.failPrecheck = false
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		f.writeInstallation(w)
	case revoke:
		w.WriteHeader(http.StatusNoContent)
	case jiraCheck:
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

func (f *fakeServer) mintToken(w http.ResponseWriter) {
	if f.suspended {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	if f.mintStatus != 0 {
		w.WriteHeader(f.mintStatus)
		return
	}

	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(tokenJSON))
}

func (f *fakeServer) writeInstallation(w http.ResponseWriter) {
	if f.suspended {
		_, _ = w.Write([]byte(suspendedJSON))
		return
	}

	_, _ = w.Write([]byte(unsuspendedJSON))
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

func jiraEnv(site string) []byte {
	return []byte("JIRA_SITE=" + site + "\nJIRA_EMAIL=bot@example.com\nJIRA_TOKEN=" + jiraToken + "\n")
}

func newKill(t *testing.T, srv *fakeServer, cmd *fakeCommand, out *bytes.Buffer) *kill.Kill {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	ts := httptest.NewTLSServer(srv)
	t.Cleanup(ts.Close)

	return &kill.Kill{
		Run:    cmd.Run,
		VMName: "xena-dev",
		App: github.App{
			ID:             1,
			InstallationID: 42,
			Key:            key,
			API:            ts.URL,
			HTTP:           ts.Client(),
		},
		Jira: jiraEnv(ts.URL),
		HTTP: ts.Client(),
		Out:  out,
	}
}

func TestKill_Execute(t *testing.T) {
	allCalls := []string{precheck, mint, suspend, probe, check, revoke, jiraCheck}

	tests := []struct {
		name         string
		failCommand  string
		srv          *fakeServer
		jiraSite     string
		loadFails    bool
		wantErr      []string
		wantOut      []string
		wantNotInOut []string
		wantCalls    []string
	}{
		{
			name:      "happy path - every step runs",
			srv:       &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusUnauthorized},
			wantOut:   []string{"cut: ok", "suspend: ok", "verify github token: ok", "jira-bot-token: still accepted"},
			wantCalls: allCalls,
		},
		{
			name: "happy path - already suspended skips the probe",
			srv:  &fakeServer{suspended: true},
			wantOut: []string{
				"probe token: skipped (already suspended)",
				"suspend: skipped (already suspended)",
				"verify suspension: ok",
			},
			wantCalls: []string{precheck, check, jiraCheck},
		},
		{
			name: "happy path - failed pre-check still suspends",
			srv: &fakeServer{
				failPrecheck:  true,
				suspendStatus: http.StatusNoContent,
				probeStatus:   http.StatusUnauthorized,
			},
			wantOut:   []string{"probe token: ok", "suspend: ok", "verify suspension: ok"},
			wantCalls: allCalls,
		},
		{
			name:        "error - cut command fails",
			failCommand: "systemctl start xena-cut.service",
			srv:         &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusUnauthorized},
			wantErr:     []string{"cutting network"},
			wantOut:     []string{"cut: FAILED: cutting network"},
			wantCalls:   allCalls,
		},
		{
			name:        "error - token service stop fails",
			failCommand: "systemctl --user stop",
			srv:         &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusUnauthorized},
			wantErr:     []string{"stopping token service"},
			wantCalls:   allCalls,
		},
		{
			name:        "error - pause fails",
			failCommand: "virsh",
			srv:         &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusUnauthorized},
			wantErr:     []string{"pausing vm"},
			wantCalls:   allCalls,
		},
		{
			name:      "error - suspend answers 500",
			srv:       &fakeServer{suspendStatus: http.StatusInternalServerError, probeStatus: http.StatusUnauthorized},
			wantErr:   []string{"suspending installation: unexpected status: 500", "installation not suspended"},
			wantCalls: allCalls,
		},
		{
			name:      "error - probe token still accepted",
			srv:       &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusOK},
			wantErr:   []string{"github token still accepted"},
			wantCalls: allCalls,
		},
		{
			name: "error - installation not suspended",
			srv: &fakeServer{
				suspendStatus: http.StatusNoContent,
				ignoreSuspend: true,
				probeStatus:   http.StatusUnauthorized,
			},
			wantErr:   []string{"installation not suspended"},
			wantCalls: allCalls,
		},
		{
			name:      "error - minting the probe fails",
			srv:       &fakeServer{mintStatus: http.StatusInternalServerError, suspendStatus: http.StatusNoContent},
			wantErr:   []string{"minting probe token"},
			wantCalls: []string{precheck, mint, suspend, check, jiraCheck},
		},
		{
			name:      "error - jira site not https",
			srv:       &fakeServer{suspendStatus: http.StatusNoContent, probeStatus: http.StatusUnauthorized},
			jiraSite:  "http://jira.example.com",
			wantErr:   []string{"jira site is not https"},
			wantCalls: []string{precheck, mint, suspend, probe, check, revoke},
		},
		{
			name: "error - jira answers 500",
			srv: &fakeServer{
				suspendStatus: http.StatusNoContent,
				probeStatus:   http.StatusUnauthorized,
				jiraStatus:    http.StatusInternalServerError,
			},
			wantErr:      []string{"checking jira token: unexpected status: 500"},
			wantNotInOut: []string{"still accepted"},
			wantCalls:    allCalls,
		},
		{
			name:      "error - secrets fail to load",
			loadFails: true,
			wantErr:   []string{"reading secrets"},
			wantOut:   []string{"load secrets: FAILED", "github: FAILED", "jira-bot-token: FAILED"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			srv := tc.srv
			if srv == nil {
				srv = &fakeServer{}
			}

			if srv.jiraStatus == 0 {
				srv.jiraStatus = http.StatusOK
			}

			cmd := &fakeCommand{fail: tc.failCommand}
			var out bytes.Buffer
			k := newKill(t, srv, cmd, &out)

			if tc.jiraSite != "" {
				k.Jira = jiraEnv(tc.jiraSite)
			}

			if tc.loadFails {
				k.Load = func(context.Context) (github.App, []byte, error) {
					return github.App{}, nil, errSecrets
				}
			}

			// when
			err := k.Execute(context.Background())

			// then
			if len(tc.wantErr) == 0 {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				for _, want := range tc.wantErr {
					assert.Contains(t, err.Error(), want)
				}

				assert.NotContains(t, err.Error(), probeToken)
				assert.NotContains(t, err.Error(), jiraToken)
			}

			assert.Equal(t, allCommands, cmd.calls)
			assert.Equal(t, tc.wantCalls, srv.calls)

			for _, want := range append(tc.wantOut, manualLinks...) {
				assert.Contains(t, out.String(), want)
			}

			for _, unwanted := range append(tc.wantNotInOut, probeToken, jiraToken) {
				assert.NotContains(t, out.String(), unwanted)
			}
		})
	}
}

func TestKill_Verify(t *testing.T) {
	tests := []struct {
		name       string
		suspended  bool
		jiraStatus int
		loadFails  bool
		wantErr    string
		wantOut    string
		wantCalls  []string
	}{
		{
			name:       "happy path - suspended and jira token rejected",
			suspended:  true,
			jiraStatus: http.StatusUnauthorized,
			wantOut:    "jira-bot-token: rejected",
			wantCalls:  []string{check, jiraCheck},
		},
		{
			name:       "error - jira token still accepted",
			suspended:  true,
			jiraStatus: http.StatusOK,
			wantErr:    "jira bot token still accepted",
			wantOut:    "jira-bot-token: still accepted",
			wantCalls:  []string{check, jiraCheck},
		},
		{
			name:       "error - installation not suspended",
			jiraStatus: http.StatusUnauthorized,
			wantErr:    "installation not suspended",
			wantOut:    "verify suspension: FAILED",
			wantCalls:  []string{check, jiraCheck},
		},
		{
			name:      "error - secrets fail to load",
			loadFails: true,
			wantErr:   "reading secrets",
			wantOut:   "load secrets: FAILED",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			srv := &fakeServer{suspended: tc.suspended, jiraStatus: tc.jiraStatus}
			cmd := &fakeCommand{}
			var out bytes.Buffer
			k := newKill(t, srv, cmd, &out)

			if tc.loadFails {
				k.Load = func(context.Context) (github.App, []byte, error) {
					return github.App{}, nil, errSecrets
				}
			}

			// when
			err := k.Verify(context.Background())

			// then
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			}

			assert.Contains(t, out.String(), tc.wantOut)
			assert.Empty(t, cmd.calls)
			assert.Equal(t, tc.wantCalls, srv.calls)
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
