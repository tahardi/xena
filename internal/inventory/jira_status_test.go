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
		name    string
		site    string
		want    int
		wantErr error
	}{
		{name: "happy path - status returned", want: http.StatusUnauthorized},
		{name: "error - site not https", site: "http://example.com", wantErr: inventory.ErrInsecureSite},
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
			secret := []byte("JIRA_SITE=" + site + "\nJIRA_EMAIL=bot@example.com\nJIRA_TOKEN=test-token\n")

			// when
			got, err := inventory.JiraStatus(context.Background(), srv.Client(), secret)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantErr == nil, called)
		})
	}
}
