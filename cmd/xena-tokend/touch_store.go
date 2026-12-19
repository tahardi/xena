package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/secrets"
)

type touchStore struct {
	store   secrets.Store
	desktop notify.Desktop
	out     io.Writer
	logger  *slog.Logger
}

func newTouchStore(out io.Writer, logger *slog.Logger) (*touchStore, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return nil, fmt.Errorf("building secrets store: %w", err)
	}

	store.Prompt = nil

	return &touchStore{store: store, desktop: notify.Desktop{Run: notify.ExecRun}, out: out, logger: logger}, nil
}

func (s *touchStore) Get(ctx context.Context, name string) ([]byte, error) {
	reason := "to unlock " + name + " for the next four hours"

	_, _ = fmt.Fprintln(s.out, "touch your YubiKey "+reason)

	if err := s.desktop.Show(ctx, "Touch your YubiKey", reason, false); err != nil {
		s.logger.Warn("sending desktop notification", "error", err)
	}

	return s.store.Get(ctx, name)
}

func (s *touchStore) Version(name string) (string, error) {
	return s.store.Version(name)
}
