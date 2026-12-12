package netrange

import (
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	localTTL     = time.Minute
	ipv6LinkBits = 64
)

type Local struct {
	addrs func() ([]net.Addr, error)
	now   func() time.Time

	mu       sync.Mutex
	prefixes []netip.Prefix
	read     time.Time
}

func NewLocal(addrs func() ([]net.Addr, error), now func() time.Time) *Local {
	return &Local{addrs: addrs, now: now}
}

func (l *Local) Prefixes() ([]netip.Prefix, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.read.IsZero() && l.now().Before(l.read.Add(localTTL)) {
		return l.prefixes, nil
	}

	addrs, err := l.addrs()
	if err != nil {
		return l.prefixes, fmt.Errorf("reading local addresses: %w", err)
	}

	l.prefixes = localPrefixes(addrs)
	l.read = l.now()
	return l.prefixes, nil
}

func (l *Local) Refused(ip netip.Addr) (bool, error) {
	prefixes, err := l.Prefixes()
	if err != nil && len(prefixes) == 0 {
		return true, err
	}

	ip = ip.Unmap()
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true, nil
		}
	}
	return false, nil
}

func localPrefixes(addrs []net.Addr) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(addrs))
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}

		ip, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}

		ip = ip.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))

		ones, bits := ipNet.Mask.Size()
		if ip.Is6() && ip.IsGlobalUnicast() && bits == ip.BitLen() && ones > 0 {
			prefixes = append(prefixes, netip.PrefixFrom(ip, min(ones, ipv6LinkBits)).Masked())
		}
	}
	return prefixes
}
