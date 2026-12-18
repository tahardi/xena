package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func scratchWorkVM() VM {
	return VM{
		Version:   1,
		Name:      "xena-dev",
		CPUs:      8,
		MemoryMiB: 16384,
		DiskGiB:   120,
		Network: VMNetwork{
			Bridge:        "xena0",
			BridgeAddress: "192.168.150.1",
			VMAddress:     "192.168.150.10",
			Prefix:        24,
			MAC:           "52:54:00:78:65:6e",
		},
		ProxyPort:         3128,
		ClaudeCodeVersion: "2.1.310",
		Repos:             []string{"tahardi/xena"},
		Scratch: VMScratch{
			Name:      "xena-scratch",
			CPUs:      4,
			MemoryMiB: 8192,
			DiskGiB:   40,
			Address:   "192.168.150.11",
			MAC:       "52:54:00:78:65:6f",
		},
	}
}

func TestVM_ScratchVM(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(c *VM)
		wantErr bool
	}{
		{name: "happy path - swaps in scratch values", edit: func(*VM) {}},
		{name: "happy path - disk at the minimum", edit: func(c *VM) { c.Scratch.DiskGiB = PreparedDiskGiB }},
		{name: "error - missing name", edit: func(c *VM) { c.Scratch.Name = "" }, wantErr: true},
		{name: "error - name matches work vm", edit: func(c *VM) { c.Scratch.Name = "xena-dev" }, wantErr: true},
		{name: "error - address not ipv4", edit: func(c *VM) { c.Scratch.Address = "scratch" }, wantErr: true},
		{name: "error - address is ipv6", edit: func(c *VM) { c.Scratch.Address = "fd00::11" }, wantErr: true},
		{
			name:    "error - address matches work vm",
			edit:    func(c *VM) { c.Scratch.Address = "192.168.150.10" },
			wantErr: true,
		},
		{name: "error - missing mac", edit: func(c *VM) { c.Scratch.MAC = "" }, wantErr: true},
		{
			name:    "error - mac matches work vm",
			edit:    func(c *VM) { c.Scratch.MAC = "52:54:00:78:65:6E" },
			wantErr: true,
		},
		{name: "error - no cpus", edit: func(c *VM) { c.Scratch.CPUs = 0 }, wantErr: true},
		{name: "error - no memory", edit: func(c *VM) { c.Scratch.MemoryMiB = 0 }, wantErr: true},
		{
			name:    "error - disk smaller than prepared image",
			edit:    func(c *VM) { c.Scratch.DiskGiB = 10 },
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			work := scratchWorkVM()
			tt.edit(&work)

			// when
			got, err := work.ScratchVM()

			// then
			if tt.wantErr {
				require.ErrorIs(t, err, ErrInvalidScratch)
				require.True(t, strings.HasPrefix(err.Error(), "checking scratch vm: "), err.Error())
				return
			}

			require.NoError(t, err)

			want := work
			want.Name = "xena-scratch"
			want.CPUs = 4
			want.MemoryMiB = 8192
			want.DiskGiB = work.Scratch.DiskGiB
			want.Network = work.Network
			want.Network.VMAddress = "192.168.150.11"
			want.Network.MAC = "52:54:00:78:65:6f"
			require.Equal(t, want, got)
			require.Equal(t, "xena-dev", work.Name)
			require.Equal(t, "192.168.150.10", work.Network.VMAddress)
		})
	}
}
