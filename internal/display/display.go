package display

const (
	remoteSocket = "/run/xena-display/vnc.sock"
	host         = "xena-dev"
	viewer       = "/usr/bin/xtigervncviewer"
	aaExec       = "/usr/bin/aa-exec"
	profile      = "xena-display"
)

func ViewerPath() string {
	return viewer
}

func AAExecPath() string {
	return aaExec
}

func ProfileName() string {
	return profile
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
		host,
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

func AAExecArgs(local string) []string {
	return append([]string{"-p", profile, viewer}, ViewerArgs(local)...)
}
