package vm

func SSHArgs(sshConfig string, command []string) []string {
	if len(command) == 0 {
		return []string{"-F", sshConfig, SSHHost}
	}

	return append([]string{"-F", sshConfig, SSHHost, "--"}, command...)
}

func CopyArgs(sshConfig, src, dest string) []string {
	return []string{"-F", sshConfig, "-r", src, SSHHost + ":" + dest}
}

func CheckMasterArgs(sshConfig string) []string {
	return []string{"-F", sshConfig, "-O", "check", SSHHost}
}
