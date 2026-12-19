package agent

import "path/filepath"

func (a *Agent) writeMapleConfig() error {
	return a.writeStdin(filepath.Join(a.home, ".config", "maple"), "config.json")
}
