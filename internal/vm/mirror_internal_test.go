package vm

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type mirrorTransport struct {
	status int
	err    error
	down   []string
	mu     sync.Mutex
	urls   []string
}

func (t *mirrorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.urls = append(t.urls, req.Method+" "+req.URL.String())
	t.mu.Unlock()

	if t.err != nil || slices.Contains(t.down, req.URL.Host) {
		return nil, errFake
	}

	return &http.Response{
		StatusCode: t.status,
		Status:     http.StatusText(t.status),
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}, nil
}

func TestCheckMirror(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		err           error
		wantErr       error
		wantErrSubstr string
	}{
		{name: "happy path - mirror answers", status: http.StatusOK},
		{
			name:          "error - mirror unreachable",
			err:           errFake,
			wantErr:       ErrMirror,
			wantErrSubstr: errFake.Error(),
		},
		{
			name:          "error - mirror answers with an error",
			status:        http.StatusServiceUnavailable,
			wantErr:       ErrMirror,
			wantErrSubstr: "Service Unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			transport := &mirrorTransport{status: tt.status, err: tt.err}
			client := &http.Client{Transport: transport}

			// when
			err := checkMirror(context.Background(), client, "http://mirror.test/ubuntu")

			// then
			require.Equal(t, []string{"HEAD http://mirror.test/ubuntu/dists/"}, transport.urls)

			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, tt.wantErr)
			require.Contains(t, err.Error(), "http://mirror.test/ubuntu")
			require.Contains(t, err.Error(), tt.wantErrSubstr)
		})
	}
}

func TestMachine_orderMirrors(t *testing.T) {
	tests := []struct {
		name    string
		down    []string
		want    []string
		wantErr error
	}{
		{
			name: "happy path - keeps the order when all answer",
			want: aptMirrors,
		},
		{
			name: "happy path - moves a dead mirror last",
			down: []string{"archive.ubuntu.com"},
			want: []string{aptMirrors[1], aptMirrors[2], aptMirrors[0]},
		},
		{
			name:    "error - no mirror answers",
			down:    []string{"archive.ubuntu.com", "us.archive.ubuntu.com", "mirrors.edge.kernel.org"},
			wantErr: ErrMirror,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			m := &Machine{logger: slog.New(slog.DiscardHandler)}
			client := &http.Client{Transport: &mirrorTransport{status: http.StatusOK, down: tt.down}}

			// when
			got, err := m.orderMirrors(context.Background(), client)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
	}
}
