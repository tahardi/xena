package netrange_test

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/netrange"
)

var errInterfaces = errors.New("fake interface error")

type fakeInterfaces struct {
	addrs []net.Addr
	err   error
	reads int
	now   time.Time
}

func newFakeInterfaces() *fakeInterfaces {
	return &fakeInterfaces{
		addrs: []net.Addr{
			&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("2001:db8:1::5"), Mask: net.CIDRMask(64, 128)},
		},
		now: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC),
	}
}

func (f *fakeInterfaces) Addrs() ([]net.Addr, error) {
	f.reads++
	return f.addrs, f.err
}

func (f *fakeInterfaces) Now() time.Time {
	return f.now
}

func TestLocal_Refused(t *testing.T) {
	tests := []struct {
		name string
		addr string
		want bool
	}{
		{name: "IPv4 address", addr: "203.0.113.5", want: true},
		{name: "IPv4 neighbour", addr: "203.0.113.6", want: false},
		{name: "IPv6 address", addr: "2001:db8:1::5", want: true},
		{name: "IPv6 sibling in the same block", addr: "2001:db8:1::9", want: true},
		{name: "IPv6 address in another block", addr: "2001:db8:2::9", want: false},
		{name: "IPv4-mapped address", addr: "::ffff:203.0.113.5", want: true},
		{name: "public site", addr: "93.184.216.34", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeInterfaces()
			local := netrange.NewLocal(fake.Addrs, fake.Now)

			// when
			got, err := local.Refused(netip.MustParseAddr(tt.addr))

			// then
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestLocal_Prefixes(t *testing.T) {
	t.Run("happy path - caches for a minute", func(t *testing.T) {
		// given
		fake := newFakeInterfaces()
		local := netrange.NewLocal(fake.Addrs, fake.Now)
		want := []netip.Prefix{
			netip.MustParsePrefix("203.0.113.5/32"),
			netip.MustParsePrefix("2001:db8:1::5/128"),
			netip.MustParsePrefix("2001:db8:1::/64"),
		}

		// when
		first, firstErr := local.Prefixes()
		fake.now = fake.now.Add(59 * time.Second)
		second, secondErr := local.Prefixes()

		// then
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		require.Equal(t, want, first)
		require.Equal(t, want, second)
		require.Equal(t, 1, fake.reads)
	})

	t.Run("happy path - re-reads after a minute", func(t *testing.T) {
		// given
		fake := newFakeInterfaces()
		local := netrange.NewLocal(fake.Addrs, fake.Now)
		added := netip.MustParseAddr("2001:db8:7::1")

		_, err := local.Prefixes()
		require.NoError(t, err)

		fake.addrs = append(fake.addrs, &net.IPNet{IP: added.AsSlice(), Mask: net.CIDRMask(64, 128)})

		// when
		before, beforeErr := local.Refused(added)
		fake.now = fake.now.Add(61 * time.Second)
		after, afterErr := local.Refused(added)

		// then
		require.NoError(t, beforeErr)
		require.NoError(t, afterErr)
		require.False(t, before)
		require.True(t, after)
		require.Equal(t, 2, fake.reads)
	})

	t.Run("happy path - reads this machine's own addresses", func(t *testing.T) {
		// given
		local := netrange.NewLocal(net.InterfaceAddrs, time.Now)

		// when
		got, err := local.Prefixes()

		// then
		require.NoError(t, err)
		require.NotEmpty(t, got)
	})

	t.Run("error - first read fails", func(t *testing.T) {
		// given
		fake := newFakeInterfaces()
		fake.err = errInterfaces
		local := netrange.NewLocal(fake.Addrs, fake.Now)

		// when
		prefixes, prefixesErr := local.Prefixes()
		refused, refusedErr := local.Refused(netip.MustParseAddr("93.184.216.34"))

		// then
		require.ErrorIs(t, prefixesErr, errInterfaces)
		require.ErrorContains(t, prefixesErr, "reading local addresses")
		require.Empty(t, prefixes)
		require.ErrorIs(t, refusedErr, errInterfaces)
		require.True(t, refused)
	})

	t.Run("happy path - recovers right after a failed first read", func(t *testing.T) {
		// given
		fake := newFakeInterfaces()
		fake.err = errInterfaces
		local := netrange.NewLocal(fake.Addrs, fake.Now)

		_, err := local.Prefixes()
		require.ErrorIs(t, err, errInterfaces)

		fake.err = nil

		// when
		public, publicErr := local.Refused(netip.MustParseAddr("93.184.216.34"))
		own, ownErr := local.Refused(netip.MustParseAddr("203.0.113.5"))

		// then
		require.NoError(t, publicErr)
		require.NoError(t, ownErr)
		require.False(t, public)
		require.True(t, own)
		require.Equal(t, 2, fake.reads)
	})

	t.Run("error - later read fails keeps the cached set", func(t *testing.T) {
		// given
		fake := newFakeInterfaces()
		local := netrange.NewLocal(fake.Addrs, fake.Now)

		_, err := local.Prefixes()
		require.NoError(t, err)

		fake.err = errInterfaces
		fake.now = fake.now.Add(61 * time.Second)

		// when
		got, err := local.Refused(netip.MustParseAddr("203.0.113.5"))

		// then
		require.NoError(t, err)
		require.True(t, got)
		require.Equal(t, 2, fake.reads)
	})

	entries := []struct {
		name  string
		addrs []net.Addr
		want  []netip.Prefix
	}{
		{
			name:  "happy path - single IPv6 lease refuses the whole /64",
			addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("2001:db8:1::5"), Mask: net.CIDRMask(128, 128)}},
			want: []netip.Prefix{
				netip.MustParsePrefix("2001:db8:1::5/128"),
				netip.MustParsePrefix("2001:db8:1::/64"),
			},
		},
		{
			name:  "happy path - wider IPv6 block is kept",
			addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("2001:db8:1::5"), Mask: net.CIDRMask(56, 128)}},
			want: []netip.Prefix{
				netip.MustParsePrefix("2001:db8:1::5/128"),
				netip.MustParsePrefix("2001:db8:1::/56"),
			},
		},
		{
			name:  "happy path - link-local address adds no block",
			addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("fe80::5"), Mask: net.CIDRMask(64, 128)}},
			want:  []netip.Prefix{netip.MustParsePrefix("fe80::5/128")},
		},
		{
			name: "happy path - skips bad entries and keeps later ones",
			addrs: []net.Addr{
				&net.TCPAddr{IP: net.ParseIP("198.51.100.1")},
				&net.IPNet{IP: net.IP{1, 2, 3}, Mask: net.CIDRMask(24, 32)},
				&net.IPNet{IP: net.ParseIP("203.0.113.5"), Mask: net.CIDRMask(24, 32)},
			},
			want: []netip.Prefix{netip.MustParsePrefix("203.0.113.5/32")},
		},
	}

	for _, tt := range entries {
		t.Run(tt.name, func(t *testing.T) {
			// given
			fake := newFakeInterfaces()
			fake.addrs = tt.addrs
			local := netrange.NewLocal(fake.Addrs, fake.Now)

			// when
			got, err := local.Prefixes()

			// then
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
