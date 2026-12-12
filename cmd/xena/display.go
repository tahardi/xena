package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/display"
	"github.com/tahardi/xena/internal/notify"
)

const (
	displayTimeout  = 10 * time.Second
	displayPoll     = 100 * time.Millisecond
	displayDirMode  = 0o700
	displayReason   = "open the VM display"
	displayProfiles = "/sys/kernel/security/apparmor/policy/profiles"
)

var (
	errDisplayUsage   = errors.New("usage: xena display")
	errDisplayTimeout = errors.New("timed out")
	errSSHExited      = errors.New("ssh exited")
	errDisplayProfile = errors.New("missing the xena-display AppArmor profile; rerun make install or enable AppArmor")
)

type displayDeps struct {
	start    func(ctx context.Context, name string, args ...string) (func(), <-chan error, error)
	run      func(ctx context.Context, name string, args ...string) error
	desktop  touchShower
	out      io.Writer
	logger   *slog.Logger
	profiles string
	timeout  time.Duration
	poll     time.Duration
}

func defaultDisplayDeps(logger *slog.Logger) displayDeps {
	return displayDeps{
		start:    startDisplayCommand,
		run:      runDisplayCommand,
		desktop:  notify.Desktop{Run: notify.ExecRun},
		out:      os.Stderr,
		logger:   logger,
		profiles: displayProfiles,
		timeout:  displayTimeout,
		poll:     displayPoll,
	}
}

func runDisplayCmd(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) != 0 {
		return errDisplayUsage
	}

	return runDisplay(
		ctx,
		defaultDisplayDeps(logger),
		config.StateDir(),
		filepath.Join(config.ConfigDir(), "ssh_config"),
	)
}

func runDisplay(ctx context.Context, deps displayDeps, stateDir, sshConfig string) error {
	if !displayProfileLoaded(deps.profiles) {
		return errDisplayProfile
	}

	dir := filepath.Join(stateDir, "display")
	if err := os.MkdirAll(dir, displayDirMode); err != nil {
		return fmt.Errorf("creating display directory: %w", err)
	}

	if err := os.Chmod(dir, displayDirMode); err != nil {
		return fmt.Errorf("setting display directory mode: %w", err)
	}

	local := filepath.Join(dir, "vnc.sock")
	if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing old display socket: %w", err)
	}

	announceTouch(ctx, deps.desktop, deps.out, deps.logger, displayReason)

	stop, exited, err := deps.start(ctx, "ssh", display.SSHArgs(sshConfig, local)...)
	if err != nil {
		return fmt.Errorf("starting ssh forward: %w", err)
	}
	defer stop()

	err = waitForSocket(ctx, local, exited, deps.timeout, deps.poll)
	if ctx.Err() != nil {
		return nil
	}

	if err != nil {
		return err
	}

	err = deps.run(ctx, display.AAExecPath(), display.AAExecArgs(local)...)
	if ctx.Err() != nil {
		return nil
	}

	if err != nil {
		return fmt.Errorf("running vncviewer: %w", err)
	}

	return nil
}

func displayProfileLoaded(dir string) bool {
	loaded, err := filepath.Glob(filepath.Join(dir, display.ProfileName()+".*"))

	return err == nil && len(loaded) > 0
}

func waitForSocket(ctx context.Context, path string, exited <-chan error, timeout, poll time.Duration) error {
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
			return fmt.Errorf("waiting for display socket: %w", err)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case err = <-exited:
			if err == nil {
				err = errSSHExited
			}

			return fmt.Errorf("starting ssh forward: %w", err)
		case <-deadline.C:
			return fmt.Errorf("waiting for display socket: %w after %s", errDisplayTimeout, timeout)
		case <-ticker.C:
		}
	}
}

func startDisplayCommand(ctx context.Context, name string, args ...string) (func(), <-chan error, error) {
	// #nosec G204 -- name is a fixed program and args come from the display package.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}

	exited := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		exited <- cmd.Wait()
		close(done)
	}()

	return func() {
		_ = cmd.Process.Kill()
		<-done
	}, exited, nil
}

func runDisplayCommand(ctx context.Context, name string, args ...string) error {
	// #nosec G204 -- name is a fixed program and args come from the display package.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = escapeWriter{w: os.Stdout}
	cmd.Stderr = escapeWriter{w: os.Stderr}

	return cmd.Run()
}
