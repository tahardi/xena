package vm_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vm"
)

func TestSSHArgs(t *testing.T) {
	tests := []struct {
		name    string
		command []string
		want    []string
	}{
		{
			name:    "happy path - login shell",
			command: nil,
			want:    []string{"-F", "/c/ssh_config", "xena-dev"},
		},
		{
			name:    "happy path - one command",
			command: []string{"ls", "-la"},
			want:    []string{"-F", "/c/ssh_config", "xena-dev", "--", "ls", "-la"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			sshConfig := "/c/ssh_config"

			// when
			got := vm.SSHArgs(sshConfig, tt.command)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestCopyArgs(t *testing.T) {
	tests := []struct {
		name string
		dest string
		want []string
	}{
		{
			name: "happy path - into home",
			dest: "",
			want: []string{"-F", "/c/ssh_config", "-r", "/w/README.md", "xena-dev:"},
		},
		{
			name: "happy path - into a folder",
			dest: "notes/",
			want: []string{"-F", "/c/ssh_config", "-r", "/w/README.md", "xena-dev:notes/"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			sshConfig := "/c/ssh_config"

			// when
			got := vm.CopyArgs(sshConfig, "/w/README.md", tt.dest)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestCheckMasterArgs(t *testing.T) {
	t.Run("happy path - checks the shared connection", func(t *testing.T) {
		// given
		sshConfig := "/c/ssh_config"

		// when
		got := vm.CheckMasterArgs(sshConfig)

		// then
		require.Equal(t, []string{"-F", "/c/ssh_config", "-O", "check", "xena-dev"}, got)
	})
}
