package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/tahardi/xena/internal/vm"
)

type touchShower interface {
	Show(ctx context.Context, title, body string, critical bool) error
}

type touchStore struct {
	store   vm.SecretStore
	desktop touchShower
	reason  string
	out     io.Writer
	logger  *slog.Logger
}

func newTouchStore(
	store vm.SecretStore,
	desktop touchShower,
	reason string,
	out io.Writer,
	logger *slog.Logger,
) *touchStore {
	return &touchStore{store: store, desktop: desktop, reason: reason, out: out, logger: logger}
}

func (s *touchStore) Get(ctx context.Context, name string) ([]byte, error) {
	announceTouch(ctx, s.desktop, s.out, s.logger, s.reason)

	return s.store.Get(ctx, name)
}

func announceTouch(ctx context.Context, desktop touchShower, out io.Writer, logger *slog.Logger, reason string) {
	_, _ = fmt.Fprintln(out, "touch your YubiKey to "+reason)

	if err := desktop.Show(ctx, "Touch your YubiKey", "to "+reason, true); err != nil {
		logger.Warn("sending desktop notification", "error", err)
	}
}

func (s *touchStore) Put(name string, value io.Reader) error {
	return s.store.Put(name, value)
}
