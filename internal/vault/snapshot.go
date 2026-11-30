package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxSessionBytes  = 64
	maxSnapshotBytes = 2 * 1024 * 1024
	snapshotDirMode  = 0o700
	snapshotFileMode = 0o600
)

var (
	errNoSession = errors.New("no active session")
	errSessionID = errors.New("invalid session id")
)

// ponytail: one active session at a time, so a second VM session snapshots into it; per-connection ids lift it
func (s *Server) snapshot(rel string) error {
	session, err := activeSession(s.Snapshots)
	if err != nil {
		return err
	}

	content, err := os.ReadFile(filepath.Join(s.Policy.Root(), filepath.FromSlash(rel)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading note for snapshot: %w", err)
	}

	if len(content) > maxSnapshotBytes {
		return nil
	}

	dst := filepath.Join(s.Snapshots, session, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), snapshotDirMode); err != nil {
		return fmt.Errorf("creating snapshot folder: %w", err)
	}

	file, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, snapshotFileMode)
	if errors.Is(err, os.ErrExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("creating note snapshot: %w", err)
	}

	_, err = file.Write(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("writing note snapshot: %w", err)
	}
	return nil
}

func activeSession(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "session"))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("reading active session: %w", errNoSession)
	}

	if err != nil {
		return "", fmt.Errorf("reading active session: %w", err)
	}

	id := strings.TrimSpace(string(raw))
	if id == "" {
		return "", fmt.Errorf("reading active session: %w", errNoSession)
	}

	if len(id) > maxSessionBytes || strings.ContainsFunc(id, notSessionRune) {
		return "", fmt.Errorf("reading active session: %w", errSessionID)
	}
	return id, nil
}

func notSessionRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		return false
	default:
		return true
	}
}
