package config

import (
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const fullVM = `version: 1
name: xena-dev
image:
  url: https://cloud-images.ubuntu.com/releases/26.04/ubuntu-26.04-server-cloudimg-amd64.img
  sha256: "0000000000000000000000000000000000000000000000000000000000000000"
cpus: 8
memory_mib: 16384
disk_gib: 120
network:
  bridge: xena0
  bridge_address: 192.168.150.1
  vm_address: 192.168.150.10
  prefix: 24
  mac: "52:54:00:78:65:6e"
proxy_port: 3128
grant:
  default_hours: 4
  max_hours: 8
expose:
  iphone_address: "192.0.2.50"
  default_hours: 4
  max_hours: 8
prompt_timeout_seconds: 60
claude_code_version: "2.1.310"
npm_version: "11.21.2"
git:
  name: xena-bot
  email: bot@example.com
scratch:
  name: xena-scratch
  cpus: 4
  memory_mib: 8192
  disk_gib: 40
  address: 192.168.150.11
  mac: "52:54:00:78:65:6f"
`

func TestLoadVM(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		want    VM
		wantErr error
	}{
		{
			name: "happy path - full file",
			file: fullVM,
			want: VM{
				Version: 1,
				Name:    "xena-dev",
				Image: VMImage{
					URL:    "https://cloud-images.ubuntu.com/releases/26.04/ubuntu-26.04-server-cloudimg-amd64.img",
					SHA256: "0000000000000000000000000000000000000000000000000000000000000000",
				},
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
				ProxyPort:            3128,
				Grant:                VMGrant{DefaultHours: 4, MaxHours: 8},
				Expose:               VMExpose{IPhoneAddress: "192.0.2.50", DefaultHours: 4, MaxHours: 8},
				PromptTimeoutSeconds: 60,
				ClaudeCodeVersion:    "2.1.310",
				NpmVersion:           "11.21.2",
				Git:                  VMGit{Name: "xena-bot", Email: "bot@example.com"},
				Scratch: VMScratch{
					Name:      "xena-scratch",
					CPUs:      4,
					MemoryMiB: 8192,
					DiskGiB:   40,
					Address:   "192.168.150.11",
					MAC:       "52:54:00:78:65:6f",
				},
			},
		},
		{
			name:    "error - version above current",
			file:    "version: 2\n",
			wantErr: ErrUnknownVersion,
		},
		{
			name:    "error - missing version",
			file:    "name: xena-dev\n",
			wantErr: ErrMissingVersion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "vm.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.file), 0o640))

			// when
			got, err := LoadVM(path)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
	}
	t.Run("happy path - repo file", func(t *testing.T) {
		// given
		path := filepath.Join("..", "..", "config", "vm.yaml")

		// when
		got, err := LoadVM(path)

		// then
		require.NoError(t, err)
		require.Equal(t, "xena-dev", got.Name)
		require.Equal(t, 8, got.Expose.MaxHours)
		require.Regexp(t, `^[0-9a-f]{64}$`, got.Image.SHA256)
		require.Regexp(
			t,
			`^https://cloud-images\.ubuntu\.com/releases/26\.04/release-[0-9]{8}/ubuntu-26\.04-server-cloudimg-amd64\.img$`,
			got.Image.URL,
		)
		require.Regexp(t, `^52:54:00(:[0-9a-f]{2}){3}$`, got.Network.MAC)
		require.Regexp(t, `^[0-9]+\.[0-9]+\.[0-9]+$`, got.ClaudeCodeVersion)
		require.Regexp(t, `^[0-9]+\.[0-9]+\.[0-9]+$`, got.NpmVersion)
		require.Empty(t, got.DotclaudeRef)

		scratch, err := netip.ParseAddr(got.Scratch.Address)
		require.NoError(t, err)
		require.True(t, scratch.Is4())
		require.NotEqual(t, got.Network.VMAddress, got.Scratch.Address)
		require.Regexp(t, `^52:54:00(:[0-9a-f]{2}){3}$`, got.Scratch.MAC)
		require.NotEqual(t, got.Network.MAC, got.Scratch.MAC)
		require.NotEqual(t, got.Name, got.Scratch.Name)
	})
	t.Run("error - misspelled key", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "vm.yaml")
		require.NoError(t, os.WriteFile(path, []byte("version: 1\nmemory_mb: 16384\n"), 0o640))

		// when
		_, err := LoadVM(path)

		// then
		require.ErrorContains(t, err, "decoding")
	})
	t.Run("error - dotclaude ref key", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "vm.yaml")
		content := "version: 1\ndotclaude_ref: \"0123456789abcdef0123456789abcdef01234567\"\n"
		require.NoError(t, os.WriteFile(path, []byte(content), 0o640))

		// when
		_, err := LoadVM(path)

		// then
		require.ErrorContains(t, err, "decoding")
	})
	t.Run("error - repos key", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "vm.yaml")
		require.NoError(t, os.WriteFile(path, []byte("version: 1\nrepos:\n  - tahardi/xena\n"), 0o640))

		// when
		_, err := LoadVM(path)

		// then
		require.ErrorContains(t, err, "decoding")
	})
	t.Run("error - file missing", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "missing.yaml")

		// when
		_, err := LoadVM(path)

		// then
		require.ErrorIs(t, err, fs.ErrNotExist)
		require.ErrorContains(t, err, "loading vm config: ")
	})
}
