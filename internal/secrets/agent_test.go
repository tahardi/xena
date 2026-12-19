package secrets_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/secrets"
)

var errFallback = errors.New("made-up fallback failure")

type fakeFallback struct {
	value string
	err   error
	gets  int
	puts  []string
}

func (f *fakeFallback) Get(_ context.Context, _ string) ([]byte, error) {
	f.gets++

	if f.err != nil {
		return nil, f.err
	}

	return []byte(f.value), nil
}

func (f *fakeFallback) Put(name string, _ io.Reader) error {
	f.puts = append(f.puts, name)

	return f.err
}

func stubSocket(t *testing.T, delay time.Duration, reply string) (string, <-chan string) {
	t.Helper()

	dir, err := os.MkdirTemp("", "agent")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	path := filepath.Join(dir, "secrets.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	requests := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		line, _ := bufio.NewReader(conn).ReadString('\n')
		requests <- line

		time.Sleep(delay)
		_, _ = io.WriteString(conn, reply)
	}()

	return path, requests
}

func missingSocket(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "secrets.sock")
}

func TestAgent_Get(t *testing.T) {
	waiting := "waiting for the token service to unlock vm-disk-key, touch your YubiKey\n"

	tests := []struct {
		name        string
		socket      func(t *testing.T) (string, <-chan string)
		fallback    *fakeFallback
		want        string
		wantErr     error
		wantGets    int
		wantPrinted string
	}{
		{
			name: "happy path - reads through the socket",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "ok 4\ndisk")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "disk",
		},
		{
			name: "happy path - a slow socket prints the waiting line",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 2*time.Second, "ok 4\ndisk")
			},
			fallback:    &fakeFallback{value: "fallback"},
			want:        "disk",
			wantPrinted: waiting,
		},
		{
			name: "happy path - falls back when the socket is missing",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return missingSocket(t), nil
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket answers with an error",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "error refusing a peer from another account\n")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket sends a short reply",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "ok 9\ndisk")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket sends a negative length",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "ok -1\n")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket sends a length that is not a number",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "ok abc\n")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket sends a length over the cap",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return stubSocket(t, 0, "ok 2000000\n")
			},
			fallback: &fakeFallback{value: "fallback"},
			want:     "fallback",
			wantGets: 1,
		},
		{
			name: "error - the socket and the fallback both fail",
			socket: func(t *testing.T) (string, <-chan string) {
				t.Helper()
				return missingSocket(t), nil
			},
			fallback: &fakeFallback{err: errFallback},
			wantErr:  errFallback,
			wantGets: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path, requests := tt.socket(t)
			var printed bytes.Buffer
			agent := secrets.NewAgent(path, tt.fallback, &printed)

			// when
			got, err := agent.Get(context.Background(), "vm-disk-key")

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, string(got))
			assert.Equal(t, tt.wantGets, tt.fallback.gets)
			assert.Equal(t, tt.wantPrinted, printed.String())

			if requests != nil {
				assert.Equal(t, "get vm-disk-key\n", <-requests)
			}
		})
	}

	t.Run("error - an invalid name never reaches the socket", func(t *testing.T) {
		// given
		fallback := &fakeFallback{err: secrets.ErrInvalidName}
		agent := secrets.NewAgent(missingSocket(t), fallback, io.Discard)

		// when
		_, err := agent.Get(context.Background(), "bad name\nget other")

		// then
		require.ErrorIs(t, err, secrets.ErrInvalidName)
		assert.Equal(t, 0, fallback.gets)
	})
}

func TestAgent_Put(t *testing.T) {
	t.Run("happy path - writes through the fallback", func(t *testing.T) {
		// given
		fallback := &fakeFallback{}
		agent := secrets.NewAgent(missingSocket(t), fallback, io.Discard)

		// when
		err := agent.Put("vm-disk-key", strings.NewReader("disk"))

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{"vm-disk-key"}, fallback.puts)
	})
}
