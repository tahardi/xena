package tokend

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errUnknownSecret = errors.New("secret not found")

type mapStore map[string]string

func (m mapStore) All(_ context.Context) (map[string][]byte, error) {
	values := map[string][]byte{}
	for name, value := range m {
		values[name] = []byte(value)
	}

	return values, nil
}

func (m mapStore) Version(name string) (string, error) {
	if _, ok := m[name]; !ok {
		return "", errUnknownSecret
	}

	return "v1", nil
}

func socketPath(t *testing.T) string {
	t.Helper()

	dir, err := os.MkdirTemp("", "tokend")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return filepath.Join(dir, "state", "secrets.sock")
}

func TestListen(t *testing.T) {
	t.Run("happy path - owner only socket", func(t *testing.T) {
		// given
		path := socketPath(t)

		// when
		ln, err := Listen(t.Context(), path)

		// then
		require.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })

		info, err := os.Lstat(path)
		require.NoError(t, err)
		assert.Equal(t, fs.ModeSocket|0o600, info.Mode()&(fs.ModeSocket|fs.ModePerm))
	})

	t.Run("happy path - replaces a stale socket", func(t *testing.T) {
		// given
		path := socketPath(t)
		stale, err := Listen(t.Context(), path)
		require.NoError(t, err)
		unix, ok := stale.(*net.UnixListener)
		require.True(t, ok)
		unix.SetUnlinkOnClose(false)
		require.NoError(t, stale.Close())

		// when
		ln, err := Listen(t.Context(), path)

		// then
		require.NoError(t, err)
		require.NoError(t, ln.Close())
	})

	t.Run("error - refuses to remove a file that is not a socket", func(t *testing.T) {
		// given
		path := socketPath(t)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("keep"), 0o600))

		// when
		_, err := Listen(t.Context(), path)

		// then
		require.ErrorIs(t, err, errNotSocket)

		kept, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "keep", string(kept))
	})
}

func TestServe(t *testing.T) {
	tests := []struct {
		name       string
		request    string
		wantPrefix string
		wantBody   string
		wantError  error
	}{
		{
			name:       "happy path - get returns the value",
			request:    "get vm-disk-key\n",
			wantPrefix: "ok 5\n",
			wantBody:   "hello",
		},
		{
			name:       "error - unknown name",
			request:    "get missing\n",
			wantPrefix: "error ",
		},
		{
			name:       "error - a malformed request",
			request:    "put vm-disk-key\n",
			wantPrefix: "error ",
		},
		{
			name:       "error - a request with no name",
			request:    "get \n",
			wantPrefix: "error ",
		},
		{
			name:       "error - the github app key is refused",
			request:    "get github-app-key\n",
			wantPrefix: "error ",
			wantError:  errNotServed,
		},
		{
			name:       "error - a request over the size cap",
			request:    "get " + strings.Repeat("a", maxRequest+10) + "\n",
			wantPrefix: "error ",
			wantError:  errMalformed,
		},
		{
			name:       "error - a request with no newline",
			request:    "get vm-disk-key",
			wantPrefix: "error ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := socketPath(t)
			ln, err := Listen(t.Context(), path)
			require.NoError(t, err)

			keyring := NewKeyring(mapStore{"vm-disk-key": "hello", "github-app-key": "app"}, time.Now, time.Hour, served)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, ln, keyring, slog.New(slog.DiscardHandler)) }()
			t.Cleanup(func() {
				cancel()
				require.NoError(t, <-done)
			})

			conn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", path)
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })

			// when
			_, err = io.WriteString(conn, tt.request)
			require.NoError(t, err)
			unix, ok := conn.(*net.UnixConn)
			require.True(t, ok)
			require.NoError(t, unix.CloseWrite())

			reply, err := io.ReadAll(bufio.NewReader(conn))
			if !errors.Is(err, syscall.ECONNRESET) {
				require.NoError(t, err)
			}

			// then
			got := string(reply)
			require.True(t, strings.HasPrefix(got, tt.wantPrefix), got)
			if tt.wantPrefix == "error " {
				assert.True(t, strings.HasSuffix(got, "\n"), got)
				assert.Equal(t, 1, strings.Count(got, "\n"), got)
				if tt.wantError != nil {
					assert.Contains(t, got, tt.wantError.Error())
				}

				return
			}

			assert.Equal(t, tt.wantBody, strings.TrimPrefix(got, tt.wantPrefix))
		})
	}

	t.Run("happy path - stops when the context ends", func(t *testing.T) {
		// given
		path := socketPath(t)
		ln, err := Listen(t.Context(), path)
		require.NoError(t, err)

		keyring := NewKeyring(mapStore{}, time.Now, time.Hour, served)
		ctx, cancel := context.WithCancel(t.Context())

		// when
		cancel()
		err = Serve(ctx, ln, keyring, slog.New(slog.DiscardHandler))

		// then
		require.NoError(t, err)
	})
}

func TestCheckPeer(t *testing.T) {
	tests := []struct {
		name    string
		peer    uint32
		own     int
		wantErr error
	}{
		{name: "happy path - same account", peer: 1000, own: 1000},
		{name: "error - a peer with another uid is refused", peer: 1001, own: 1000, wantErr: errPeerAccount},
		{name: "error - root is refused", peer: 0, own: 1000, wantErr: errPeerAccount},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// when
			err := checkPeer(tt.peer, tt.own)

			// then
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
