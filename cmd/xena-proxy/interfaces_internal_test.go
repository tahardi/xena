package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

var errInterfaces = errors.New("fake interface error")

func TestLoggedAddrs(t *testing.T) {
	addrs := []net.Addr{&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: net.CIDRMask(24, 32)}}

	tests := []struct {
		name    string
		addrs   []net.Addr
		readErr error
		wantLog []string
	}{
		{name: "happy path - returns addresses and logs nothing", addrs: addrs},
		{
			name:    "error - warns when the read fails",
			readErr: errInterfaces,
			wantLog: []string{"level=WARN", "reading interface addresses", errInterfaces.Error()},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			out := &bytes.Buffer{}
			read := loggedAddrs(
				func() ([]net.Addr, error) { return tt.addrs, tt.readErr },
				slog.New(slog.NewTextHandler(out, nil)),
			)

			// when
			got, err := read()

			// then
			require.ErrorIs(t, err, tt.readErr)
			require.Equal(t, tt.addrs, got)
			if len(tt.wantLog) == 0 {
				require.Empty(t, out.String())
			}
			for _, want := range tt.wantLog {
				require.Contains(t, out.String(), want)
			}
		})
	}
}
