package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/vm"
)

const (
	vmShellReason = "log into the VM"
	vmCopyReason  = "copy into the VM"
	vmCopyMaxArgs = 2
)

var (
	errVMShellUsage = errors.New("usage: xena vm ssh [-- COMMAND...]")
	errVMCopyUsage  = errors.New("usage: xena vm copy SRC [DEST]")
)

type vmShellDeps struct {
	run     func(ctx context.Context, name string, args ...string) error
	check   func(ctx context.Context, name string, args ...string) error
	desktop touchShower
	out     io.Writer
	logger  *slog.Logger
}

func defaultVMShellDeps(logger *slog.Logger) vmShellDeps {
	return vmShellDeps{
		run:     runAttached,
		check:   runQuiet,
		desktop: notify.Desktop{Run: notify.ExecRun},
		out:     os.Stderr,
		logger:  logger,
	}
}

func runVMShell(ctx context.Context, deps vmShellDeps, sshConfig string, args []string) error {
	var command []string
	if len(args) > 0 {
		if args[0] != "--" || len(args) == 1 {
			return errVMShellUsage
		}

		command = args[1:]
	}

	if err := prepareVMSSH(ctx, deps, sshConfig, vmShellReason); err != nil {
		return err
	}

	if err := deps.run(ctx, "ssh", vm.SSHArgs(sshConfig, command)...); err != nil {
		return fmt.Errorf("running ssh: %w", err)
	}

	return nil
}

func runVMCopy(ctx context.Context, deps vmShellDeps, sshConfig string, args []string) error {
	if len(args) == 0 || len(args) > vmCopyMaxArgs {
		return errVMCopyUsage
	}

	src, err := filepath.Abs(args[0])
	if err != nil {
		return fmt.Errorf("resolving source path: %w", err)
	}

	dest := ""
	if len(args) == vmCopyMaxArgs {
		dest = args[1]
	}

	if err = prepareVMSSH(ctx, deps, sshConfig, vmCopyReason); err != nil {
		return err
	}

	if err = deps.run(ctx, "scp", vm.CopyArgs(sshConfig, src, dest)...); err != nil {
		return fmt.Errorf("running scp: %w", err)
	}

	return nil
}

func prepareVMSSH(ctx context.Context, deps vmShellDeps, sshConfig, reason string) error {
	if _, err := os.Stat(sshConfig); err != nil {
		return fmt.Errorf("checking ssh config: %w: run make vm first", err)
	}

	if err := deps.check(ctx, "ssh", vm.CheckMasterArgs(sshConfig)...); err != nil {
		announceTouch(ctx, deps.desktop, deps.out, deps.logger, reason)
	}

	return nil
}

func runAttached(ctx context.Context, name string, args ...string) error {
	// #nosec G204 G702 -- name is ssh or scp, and the user typed the remote command on purpose.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func runQuiet(ctx context.Context, name string, args ...string) error {
	// #nosec G204 G702 -- name is ssh and args come from the vm package.
	return exec.CommandContext(ctx, name, args...).Run()
}
