package github_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
)

func TestTokenAccepted(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		want    bool
		wantErr error
	}{
		{name: "happy path - accepted", status: http.StatusOK, want: true},
		{name: "happy path - unauthorized", status: http.StatusUnauthorized, want: false},
		{name: "happy path - forbidden", status: http.StatusForbidden, want: false},
		{name: "error - unexpected status", status: http.StatusInternalServerError, wantErr: github.ErrUnexpectedStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/installation/repositories", r.URL.Path)
				assert.Equal(t, "Bearer ghs_madeup", r.Header.Get("Authorization"))
				assert.Equal(t, "2022-11-28", r.Header.Get("X-Github-Api-Version"))

				w.WriteHeader(tt.status)
			}))
			t.Cleanup(srv.Close)

			// when
			got, err := github.TokenAccepted(context.Background(), srv.URL, "ghs_madeup", srv.Client())

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
			if err != nil {
				assert.NotContains(t, err.Error(), "ghs_madeup")
			}
		})
	}
}
