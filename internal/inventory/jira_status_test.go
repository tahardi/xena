package inventory_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/inventory"
)

func TestJiraStatus(t *testing.T) {
	tests := []struct {
		name     string
		site     string
		email    string
		token    string
		stopSite bool
		want     int
		wantErr  error
		wantCall bool
	}{
		{
			name:     "happy path - status returned",
			email:    "bot@example.com",
			token:    "test-token",
			want:     http.StatusUnauthorized,
			wantCall: true,
		},
		{
			name:    "error - site not https",
			site:    "http://example.com",
			email:   "bot@example.com",
			token:   "test-token",
			wantErr: inventory.ErrInsecureSite,
		},
		{name: "error - token missing", email: "bot@example.com", wantErr: inventory.ErrIncompleteJiraSecret},
		{name: "error - email missing", token: "test-token", wantErr: inventory.ErrIncompleteJiraSecret},
		{
			name:     "error - site unreachable",
			email:    "bot@example.com",
			token:    "test-token",
			stopSite: true,
			wantErr:  inventory.ErrJiraUnreachable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			called := false
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				user, pass, ok := r.BasicAuth()
				assert.True(t, ok)
				assert.Equal(t, "bot@example.com", user)
				assert.Equal(t, "test-token", pass)
				assert.Equal(t, "/rest/api/3/myself", r.URL.Path)

				w.WriteHeader(http.StatusUnauthorized)
			}))
			t.Cleanup(srv.Close)

			site := srv.URL
			if tt.site != "" {
				site = tt.site
			}

			secret := []byte("JIRA_SITE=" + site + "\n")
			if tt.email != "" {
				secret = append(secret, "JIRA_EMAIL="+tt.email+"\n"...)
			}

			if tt.token != "" {
				secret = append(secret, "JIRA_TOKEN="+tt.token+"\n"...)
			}

			client := srv.Client()
			if tt.stopSite {
				srv.Close()
			}

			// when
			got, err := inventory.JiraStatus(context.Background(), client, secret)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantCall, called)
		})
	}
}
