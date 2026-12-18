package main

import (
	"context"
	"fmt"
	"io"

	"github.com/tahardi/xena/internal/vm"
)

type vmLogReader interface {
	State(ctx context.Context) (string, error)
	CloudInitLog(ctx context.Context) ([]string, error)
}

func printVMLogs(ctx context.Context, m vmLogReader, out io.Writer) error {
	state, err := m.State(ctx)
	if err != nil {
		return fmt.Errorf("reading first-boot log: %w", err)
	}

	if state != vm.StateRunning {
		return fmt.Errorf("reading first-boot log: %w: %s", vm.ErrNotRunning, state)
	}

	lines, err := m.CloudInitLog(ctx)
	if err != nil {
		return err
	}

	w := escapeWriter{w: out}
	for _, line := range lines {
		if _, err = fmt.Fprintln(w, line); err != nil {
			return err
		}
	}

	return nil
}
