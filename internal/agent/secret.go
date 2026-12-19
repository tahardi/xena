package agent

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	dirMode    = 0o700
	fileMode   = 0o600
	jiraSecret = "jira-token"
)

func isSecretName(name string) bool {
	switch name {
	case jiraSecret, "aws-credentials", "gcp-token":
		return true
	default:
		return false
	}
}

func (a *Agent) xenaDir() string {
	return filepath.Join(a.home, ".config", "xena")
}

func (a *Agent) writeSecret(name string) error {
	if err := a.writeStdin(a.xenaDir(), name); err != nil {
		return err
	}

	if name == jiraSecret {
		return a.linkJiraEnv(filepath.Join(a.xenaDir(), name))
	}

	return nil
}

func (a *Agent) writeStdin(dir, name string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	if err := os.Chmod(dir, dirMode); err != nil {
		return fmt.Errorf("setting mode on %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return fmt.Errorf("creating temp file for %s: %w", name, err)
	}
	defer os.Remove(tmp.Name())

	n, err := io.Copy(tmp, a.stdin)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}

	if n == 0 {
		return ErrEmptyValue
	}

	if err := os.Chmod(tmp.Name(), fileMode); err != nil {
		return fmt.Errorf("setting mode on %s: %w", name, err)
	}

	path := filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replacing %s: %w", name, err)
	}

	return nil
}

func (a *Agent) linkJiraEnv(target string) error {
	dir := filepath.Join(a.home, ".config", "jira")
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("linking jira env: %w", err)
	}

	tmp := filepath.Join(dir, ".env.link")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("linking jira env: %w", err)
	}

	if err := os.Symlink(target, tmp); err != nil {
		return fmt.Errorf("linking jira env: %w", err)
	}

	if err := os.Rename(tmp, filepath.Join(dir, "env")); err != nil {
		return fmt.Errorf("linking jira env: %w", err)
	}

	return nil
}

func (a *Agent) clearSecret(name string) error {
	err := os.Remove(filepath.Join(a.xenaDir(), name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", name, err)
	}

	return nil
}
