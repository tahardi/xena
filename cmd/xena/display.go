package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/display"
)

const (
	displayTimeout = 10 * time.Second
	displayPoll    = 100 * time.Millisecond
	displayDirMode = 0o700
)

var (
	errDisplayUsage   = errors.New("usage: xena display")
	errDisplayTimeout = errors.New("timed out")
)

type displayDeps struct {
	start   func(ctx context.Context, name string, args ...string) (func(), error)
	run     func(ctx context.Context, name string, args ...string) error
	timeout time.Duration
	poll    time.Duration
}

func defaultDisplayDeps() displayDeps {
	return displayDeps{
		start:   startDisplayCommand,
		run:     runDisplayCommand,
		timeout: displayTimeout,
		poll:    displayPoll,
	}
}

func runDisplayCmd(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return errDisplayUsage
	}

	return runDisplay(ctx, defaultDisplayDeps(), config.StateDir(), filepath.Join(config.ConfigDir(), "ssh_config"))
}

func runDisplay(ctx context.Context, deps displayDeps, stateDir, sshConfig string) error {
	dir := filepath.Join(stateDir, "display")
	if err := os.MkdirAll(dir, displayDirMode); err != nil {
		return fmt.Errorf("creating display directory: %w", err)
	}

	if err := os.Chmod(dir, displayDirMode); err != nil {
		return fmt.Errorf("creating display directory: %w", err)
	}

	local := filepath.Join(dir, "vnc.sock")
	if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing old display socket: %w", err)
	}

	stop, err := deps.start(ctx, "ssh", display.SSHArgs(sshConfig, local)...)
	if err != nil {
		return fmt.Errorf("starting ssh forward: %w", err)
	}
	defer stop()

	if err = waitForSocket(ctx, local, deps.timeout, deps.poll); err != nil {
		return fmt.Errorf("waiting for display socket: %w", err)
	}

	if err = deps.run(ctx, "vncviewer", display.ViewerArgs(local)...); err != nil {
		return fmt.Errorf("running vncviewer: %w", err)
	}

	return nil
}

func waitForSocket(ctx context.Context, path string, timeout, poll time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		_, err := os.Stat(path)
		if err == nil {
			return nil
		}

		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("%w after %s", errDisplayTimeout, timeout)
		case <-ticker.C:
		}
	}
}

func startDisplayCommand(ctx context.Context, name string, args ...string) (func(), error) {
	// #nosec G204 -- name is a fixed program and args come from the display package.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}, nil
}

func runDisplayCommand(ctx context.Context, name string, args ...string) error {
	// #nosec G204 -- name is a fixed program and args come from the display package.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}
