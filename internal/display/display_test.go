package display_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/display"
)

func requireNoForwarding(t *testing.T, args []string) {
	t.Helper()

	for _, arg := range args {
		require.NotContains(t, []string{"-X", "-Y", "-A"}, arg)
	}
}

func TestSSHArgs(t *testing.T) {
	tests := []struct {
		name      string
		sshConfig string
		local     string
		want      []string
	}{
		{
			name:      "happy path - forwards the display socket",
			sshConfig: "/home/taylor/.config/xena/ssh_config",
			local:     "/home/taylor/.local/state/xena/display/vnc.sock",
			want: []string{
				"-F", "/home/taylor/.config/xena/ssh_config",
				"-N",
				"-o", "ControlMaster=no",
				"-o", "ControlPath=none",
				"-o", "ExitOnForwardFailure=yes",
				"-o", "StreamLocalBindUnlink=yes",
				"-L", "/home/taylor/.local/state/xena/display/vnc.sock:/run/xena-display/vnc.sock",
				"xena-dev",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			sshConfig, local := tt.sshConfig, tt.local

			// when
			got := display.SSHArgs(sshConfig, local)

			// then
			require.Equal(t, tt.want, got)
			requireNoForwarding(t, got)

			for i, arg := range got {
				if arg != "-L" {
					continue
				}

				target := got[i+1]
				require.True(t, strings.HasPrefix(target, "/"), target)
				require.True(t, strings.HasSuffix(target, ":/run/xena-display/vnc.sock"), target)
			}
		})
	}
}

func TestViewerArgs(t *testing.T) {
	tests := []struct {
		name  string
		local string
		want  []string
	}{
		{
			name:  "happy path - no clipboard, not shared, no login",
			local: "/home/taylor/.local/state/xena/display/vnc.sock",
			want: []string{
				"-AcceptClipboard=0",
				"-SendClipboard=0",
				"-SendPrimary=0",
				"-Shared=0",
				"-SecurityTypes=None",
				"/home/taylor/.local/state/xena/display/vnc.sock",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			local := tt.local

			// when
			got := display.ViewerArgs(local)

			// then
			require.Equal(t, tt.want, got)
			requireNoForwarding(t, got)
			require.NotContains(t, got, "-L")
		})
	}
}

func TestViewerPath(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{
			name: "happy path - pins the tigervnc binary",
			want: "/usr/bin/xtigervncviewer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			want := tt.want

			// when
			got := display.ViewerPath()

			// then
			require.Equal(t, want, got)
		})
	}
}

func TestAAExecPath(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{
			name: "happy path - pins the apparmor exec tool",
			want: "/usr/bin/aa-exec",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			want := tt.want

			// when
			got := display.AAExecPath()

			// then
			require.Equal(t, want, got)
		})
	}
}

func TestAAExecArgs(t *testing.T) {
	tests := []struct {
		name  string
		local string
		want  []string
	}{
		{
			name:  "happy path - confines the viewer with the display profile",
			local: "/home/taylor/.local/state/xena/display/vnc.sock",
			want: []string{
				"-p", "xena-display",
				"/usr/bin/xtigervncviewer",
				"-AcceptClipboard=0",
				"-SendClipboard=0",
				"-SendPrimary=0",
				"-Shared=0",
				"-SecurityTypes=None",
				"/home/taylor/.local/state/xena/display/vnc.sock",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			local := tt.local

			// when
			got := display.AAExecArgs(local)

			// then
			require.Equal(t, tt.want, got)
			requireNoForwarding(t, got)
			require.NotContains(t, got, "-L")
			require.NotContains(t, got, "--")
		})
	}
}
