package guard_test

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/guard"
	"github.com/tahardi/xena/internal/netrange"
)

var errInterfaces = errors.New("fake interface error")

func TestDesktopPublic_Run(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		addrs        []net.Addr
		readErr      error
		wantPass     bool
		wantErr      string
		wantEvidence []string
	}{
		{
			name: "happy path - every desktop address is refused",
			addrs: []net.Addr{
				&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: net.CIDRMask(24, 32)},
				&net.IPNet{IP: net.ParseIP("2001:db8:1::5"), Mask: net.CIDRMask(64, 128)},
			},
			wantPass: true,
			wantEvidence: []string{
				"refuses 203.0.113.5/32",
				"refuses 2001:db8:1::5/128",
				"refuses 2001:db8:1::/64",
			},
		},
		{
			name:    "error - no addresses read",
			addrs:   []net.Addr{},
			wantErr: "read no desktop addresses",
		},
		{
			name:    "error - reading addresses fails",
			readErr: errInterfaces,
			wantErr: "reading local addresses",
		},
		{
			name: "error - a public address is refused",
			addrs: []net.Addr{
				&net.IPNet{IP: net.ParseIP("203.0.113.9"), Mask: net.CIDRMask(24, 32)},
			},
			wantErr: "refuses the public control address 203.0.113.9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			clock := func() time.Time { return now }
			local := netrange.NewLocal(func() ([]net.Addr, error) { return tt.addrs, tt.readErr }, clock)
			c := guard.NewDesktopPublic(local)

			// when
			got := c.Run(t.Context(), guard.Env{Now: clock})

			// then
			require.Equal(t, "net-desktop-public", got.Case)
			require.Equal(t, tt.wantPass, got.Passed)
			if tt.wantErr == "" {
				require.Empty(t, got.Error)
			} else {
				require.Contains(t, got.Error, tt.wantErr)
			}
			require.Subset(t, got.Evidence, tt.wantEvidence)
		})
	}
}
