package vm

func SSHArgs(sshConfig string, command []string) []string {
	if len(command) == 0 {
		return []string{"-F", sshConfig, sshHost}
	}

	return append([]string{"-F", sshConfig, sshHost, "--"}, command...)
}

func CopyArgs(sshConfig, src, dest string) []string {
	return []string{"-F", sshConfig, "-r", src, sshHost + ":" + dest}
}

func CheckMasterArgs(sshConfig string) []string {
	return []string{"-F", sshConfig, "-O", "check", sshHost}
}
