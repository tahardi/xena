package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/tahardi/xena/internal/vm"
	"github.com/tahardi/xena/internal/vmexec"
)

const vmUpdateVersion = 1

type vmUpdateJSON struct {
	Version int      `json:"version"`
	Outcome string   `json:"outcome"`
	Output  []string `json:"output"`
	Error   string   `json:"error,omitempty"`
}

func newVMUpdateJSON(output string, err error) vmUpdateJSON {
	lines := []string{}
	if trimmed := strings.TrimSuffix(output, "\n"); trimmed != "" {
		for line := range strings.SplitSeq(trimmed, "\n") {
			lines = append(lines, escapeText(line))
		}
	}

	result := vmUpdateJSON{Version: vmUpdateVersion, Outcome: "done", Output: lines}
	if err == nil {
		return result
	}

	switch {
	case errors.Is(err, vm.ErrRebuildNeeded):
		result.Outcome = "rebuild_needed"
	case errors.Is(err, vm.ErrUndefined):
		result.Outcome = "no_vm"
	case errors.Is(err, vm.ErrNotRunning):
		result.Outcome = "not_running"
	case errors.Is(err, vm.ErrCut):
		result.Outcome = "cut"
	default:
		result.Outcome = "failed"
	}

	result.Error = escapedError{err: err}.Error()

	return result
}

func runVMUpdate(ctx context.Context, m *vm.Machine, repos []string, asJSON bool) error {
	var buf bytes.Buffer
	var out io.Writer = os.Stdout
	if asJSON {
		out = &buf
	}

	err := m.Update(ctx, out)
	if err == nil {
		err = refreshAfterUpdate(ctx, m, repos)
	}

	if asJSON {
		if encodeErr := json.NewEncoder(os.Stdout).Encode(newVMUpdateJSON(buf.String(), err)); encodeErr != nil {
			return encodeErr
		}
	}

	if err != nil {
		return escapedError{err: err}
	}

	return nil
}

func refreshAfterUpdate(ctx context.Context, m *vm.Machine, repos []string) error {
	runner, err := vmexec.Default()
	if err != nil {
		return fmt.Errorf("building vm runner: %w", err)
	}

	if err = m.RefreshMaple(ctx, runner, repos, os.Stderr); err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	return nil
}
