package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

const scratchMinDiskGiB = 20

var ErrInvalidScratch = errors.New("invalid scratch vm")

func (c VM) ScratchVM() (VM, error) {
	s := c.Scratch
	addr, addrErr := netip.ParseAddr(s.Address)

	checks := []struct {
		field string
		valid bool
	}{
		{"missing name", s.Name != ""},
		{"name matches work vm", s.Name != c.Name},
		{"address not ipv4", addrErr == nil && addr.Is4()},
		{"address matches work vm", s.Address != c.Network.VMAddress},
		{"missing mac", s.MAC != ""},
		{"mac matches work vm", !strings.EqualFold(s.MAC, c.Network.MAC)},
		{"no cpus", s.CPUs > 0},
		{"no memory", s.MemoryMiB > 0},
		{fmt.Sprintf("disk under %d GiB", scratchMinDiskGiB), s.DiskGiB >= scratchMinDiskGiB},
	}
	for _, check := range checks {
		if !check.valid {
			return VM{}, fmt.Errorf("checking scratch vm: %w: %s", ErrInvalidScratch, check.field)
		}
	}

	scratch := c
	scratch.Name = s.Name
	scratch.CPUs = s.CPUs
	scratch.MemoryMiB = s.MemoryMiB
	scratch.DiskGiB = s.DiskGiB
	scratch.Network.VMAddress = s.Address
	scratch.Network.MAC = s.MAC

	return scratch, nil
}
