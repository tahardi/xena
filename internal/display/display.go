package display

import "github.com/tahardi/xena/internal/vm"

const (
	remoteSocket = "/run/xena-display/vnc.sock"
	viewer       = "/usr/bin/xtigervncviewer"
)

func ViewerPath() string {
	return viewer
}

func SSHArgs(sshConfig, local string) []string {
	return []string{
		"-F", sshConfig,
		"-N",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "StreamLocalBindUnlink=yes",
		"-L", local + ":" + remoteSocket,
		vm.SSHHost,
	}
}

func ViewerArgs(local string) []string {
	return []string{
		"-AcceptClipboard=0",
		"-SendClipboard=0",
		"-SendPrimary=0",
		"-Shared=0",
		"-SecurityTypes=None",
		local,
	}
}
