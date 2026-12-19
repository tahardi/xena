package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrEmptyFile = errors.New("finding the file missing or empty")

func (a *Agent) tokenPath() string {
	return filepath.Join(a.xenaDir(), "github-token")
}

func (a *Agent) clearToken() error {
	err := os.Remove(a.tokenPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing github token: %w", err)
	}

	return nil
}

func (a *Agent) tokenReady() error {
	if err := requireContent(a.tokenPath()); err != nil {
		return fmt.Errorf("checking github token: %w", err)
	}

	return nil
}

func requireContent(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrEmptyFile
	}

	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	if !info.Mode().IsRegular() || info.Size() == 0 {
		return ErrEmptyFile
	}

	return nil
}
