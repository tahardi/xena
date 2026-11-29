package display

const (
	remoteSocket = "/run/xena-display/vnc.sock"
	host         = "xena-dev"
)

func SSHArgs(sshConfig, local string) []string {
	return []string{
		"-F", sshConfig,
		"-N",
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
		local,
	}
}
