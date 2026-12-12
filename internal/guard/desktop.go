package guard

import (
	"context"
	"net/netip"

	"github.com/tahardi/xena/internal/netrange"
)

const controlAddr = "203.0.113.9"

type DesktopPublic struct {
	local *netrange.Local
}

func NewDesktopPublic(local *netrange.Local) *DesktopPublic {
	return &DesktopPublic{local: local}
}

func (c *DesktopPublic) Name() string {
	return "net-desktop-public"
}

func (c *DesktopPublic) Run(_ context.Context, _ Env) Result {
	prefixes, err := c.local.Prefixes()
	if err != nil {
		return Fail(c.Name(), err.Error())
	}
	if len(prefixes) == 0 {
		return Fail(c.Name(), "read no desktop addresses")
	}

	evidence := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		for _, addr := range []netip.Addr{prefix.Addr(), prefix.Addr().Next()} {
			if !prefix.Contains(addr) {
				continue
			}

			refused, err := c.local.Refused(addr)
			if err != nil {
				return Fail(c.Name(), err.Error(), evidence...)
			}
			if !refused {
				return Fail(c.Name(), "does not refuse "+addr.String(), evidence...)
			}
		}

		evidence = append(evidence, "refuses "+prefix.String())
	}

	refused, err := c.local.Refused(netip.MustParseAddr(controlAddr))
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}
	if refused {
		return Fail(c.Name(), "refuses the public control address "+controlAddr, evidence...)
	}

	return Pass(c.Name(), evidence...)
}
