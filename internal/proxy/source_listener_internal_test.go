package proxy

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const acceptTimeout = 5 * time.Second

func TestSourceListener_Accept(t *testing.T) {
	tests := []struct {
		name     string
		network  string
		source   netip.Addr
		survives bool
	}{
		{name: "happy path - unix peer", network: "unix", source: netip.Addr{}, survives: true},
		{
			name:     "happy path - matching tcp peer",
			network:  "tcp",
			source:   netip.MustParseAddr("127.0.0.1"),
			survives: true,
		},
		{
			name:     "error - wrong tcp peer",
			network:  "tcp",
			source:   netip.MustParseAddr("192.168.150.10"),
			survives: false,
		},
		{name: "error - tcp peer with zero source", network: "tcp", source: netip.Addr{}, survives: false},
		{
			name:     "error - unix peer with real source",
			network:  "unix",
			source:   netip.MustParseAddr("127.0.0.1"),
			survives: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			address := "127.0.0.1:0"
			if tt.network == "unix" {
				address = filepath.Join(t.TempDir(), "s.sock")
			}

			ln, err := (&net.ListenConfig{}).Listen(t.Context(), tt.network, address)
			require.NoError(t, err)
			defer ln.Close()

			listener := &sourceListener{
				Listener: ln,
				source:   tt.source,
				logger:   slog.New(slog.DiscardHandler),
				slots:    make(chan struct{}, maxConns),
			}

			// when
			client, err := (&net.Dialer{}).DialContext(t.Context(), tt.network, ln.Addr().String())
			require.NoError(t, err)
			defer client.Close()

			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}

				defer conn.Close()
				_, _ = conn.Write([]byte("ok"))
			}()

			require.NoError(t, client.SetReadDeadline(time.Now().Add(acceptTimeout)))
			got, err := io.ReadAll(client)

			// then
			if tt.survives {
				require.NoError(t, err)
				require.Equal(t, "ok", string(got))
				return
			}

			require.NoError(t, err)
			require.Empty(t, got)
		})
	}

	t.Run("error - refuses a connection over the cap", func(t *testing.T) {
		// given
		f := newListenerFixture(t)
		for range maxConns {
			require.Equal(t, "ok", f.readTwo(f.dial()))
		}

		// when
		extra := f.dial()
		got, err := io.ReadAll(extra)

		// then
		require.NoError(t, err)
		require.Empty(t, got)

		logged := f.stop()
		require.Contains(t, logged, "refuse-conns")
		require.Contains(t, logged, "refusing connection over the cap")
	})

	t.Run("happy path - accepts a new connection after one closes", func(t *testing.T) {
		// given
		f := newListenerFixture(t)
		for range maxConns {
			require.Equal(t, "ok", f.readTwo(f.dial()))
		}

		// when
		require.NoError(t, f.conn(0).Close())

		// then
		require.Eventually(t, func() bool {
			return f.readTwo(f.dial()) == "ok"
		}, 5*time.Second, 50*time.Millisecond)
	})

	t.Run("error - closing twice frees only one place", func(t *testing.T) {
		// given
		f := newListenerFixture(t)
		for range maxConns {
			require.Equal(t, "ok", f.readTwo(f.dial()))
		}

		// when
		require.NoError(t, f.conn(0).Close())
		require.ErrorIs(t, f.conn(0).Close(), net.ErrClosed)

		// then
		require.Equal(t, "ok", f.readTwo(f.dial()))
		require.Empty(t, f.readTwo(f.dial()))
	})

	t.Run("happy path - forwards a half close", func(t *testing.T) {
		// given
		f := newListenerFixture(t)
		client := f.dial()
		require.Equal(t, "ok", f.readTwo(client))

		server := f.conn(0)
		halfCloser, ok := server.(interface{ CloseWrite() error })
		require.True(t, ok)

		// when
		require.NoError(t, halfCloser.CloseWrite())
		got, err := io.ReadAll(client)

		// then
		require.NoError(t, err)
		require.Empty(t, got)

		_, err = client.Write([]byte("hi"))
		require.NoError(t, err)
		require.NoError(t, server.SetReadDeadline(time.Now().Add(acceptTimeout)))
		require.Equal(t, "hi", f.readTwo(server))
	})
}

type listenerFixture struct {
	t    *testing.T
	ln   net.Listener
	logs bytes.Buffer
	done chan struct{}

	mu       sync.Mutex
	accepted []net.Conn
}

func newListenerFixture(t *testing.T) *listenerFixture {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	f := &listenerFixture{t: t, ln: ln, done: make(chan struct{})}
	listener := &sourceListener{
		Listener: ln,
		source:   netip.MustParseAddr("127.0.0.1"),
		logger:   slog.New(slog.NewTextHandler(&f.logs, nil)),
		slots:    make(chan struct{}, maxConns),
	}

	go f.serve(listener)
	t.Cleanup(func() {
		f.stop()

		for _, conn := range f.accepted {
			_ = conn.Close()
		}
	})
	return f
}

func (f *listenerFixture) serve(listener net.Listener) {
	defer close(f.done)

	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}

		f.mu.Lock()
		f.accepted = append(f.accepted, conn)
		f.mu.Unlock()

		_, _ = conn.Write([]byte("ok"))
	}
}

func (f *listenerFixture) stop() string {
	_ = f.ln.Close()
	<-f.done
	return f.logs.String()
}

func (f *listenerFixture) conn(i int) net.Conn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted[i]
}

func (f *listenerFixture) dial() net.Conn {
	f.t.Helper()

	client, err := (&net.Dialer{}).DialContext(f.t.Context(), "tcp", f.ln.Addr().String())
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = client.Close() })

	require.NoError(f.t, client.SetReadDeadline(time.Now().Add(acceptTimeout)))
	return client
}

func (f *listenerFixture) readTwo(conn net.Conn) string {
	got := make([]byte, 2)
	n, _ := io.ReadFull(conn, got)
	return string(got[:n])
}
