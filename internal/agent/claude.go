package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const claudePath = "PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

var (
	ErrMissingHook = errors.New("finding no hook")

	requiredHooks = []string{"Notification", "SessionStart", "Stop", "UserPromptSubmit", "PreToolUse"}
)

func (a *Agent) claudeVersion(ctx context.Context) error {
	// #nosec G204 -- a.claude is fixed in main and takes no input from the caller.
	cmd := exec.CommandContext(ctx, a.claude, "--version")
	cmd.Dir = a.home
	cmd.Env = []string{"HOME=" + a.home, claudePath}
	cmd.Stdout = a.stdout
	cmd.Stderr = a.stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("reading claude code version: %w", err)
	}

	return nil
}

func (a *Agent) checkHooks() error {
	data, err := os.ReadFile(a.settings)
	if err != nil {
		return fmt.Errorf("reading managed settings: %w", err)
	}

	var settings struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return fmt.Errorf("parsing managed settings: %w", err)
	}

	for _, hook := range requiredHooks {
		if _, ok := settings.Hooks[hook]; !ok {
			return fmt.Errorf("checking managed settings hooks: %w: %s", ErrMissingHook, hook)
		}
	}

	return nil
}

func (a *Agent) loginReady() error {
	if err := requireContent(filepath.Join(a.home, ".claude", ".credentials.json")); err != nil {
		return fmt.Errorf("checking claude login: %w", err)
	}

	return nil
}
