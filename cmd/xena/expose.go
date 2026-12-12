package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/expose"
)

var (
	errExposeUsage   = errors.New("usage: xena expose PORT [--hours N]")
	errUnexposeUsage = errors.New("usage: xena unexpose PORT")
)

type unitStarter interface {
	Start(ctx context.Context, unit string) error
}

type systemctl struct{}

func (systemctl) Start(ctx context.Context, unit string) error {
	// #nosec G204 G702 -- systemctl is fixed and the unit name is built from a validated port and hours, with no shell.
	cmd := exec.CommandContext(ctx, "systemctl", "start", unit)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func runExpose(ctx context.Context, args []string, units unitStarter, out io.Writer) error {
	vm, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml"))
	if err != nil {
		return err
	}

	flags := flag.NewFlagSet("expose", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	hours := flags.Int("hours", vm.Expose.DefaultHours, "hours the port stays open")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parsing expose flags: %w", err)
	}

	if flags.NArg() == 0 {
		return errExposeUsage
	}

	arg := flags.Arg(0)
	if err := flags.Parse(flags.Args()[1:]); err != nil {
		return fmt.Errorf("parsing expose flags: %w", err)
	}

	if flags.NArg() > 0 {
		return errExposeUsage
	}

	port, err := parsePort(arg)
	if err != nil {
		return err
	}

	if err := expose.ValidateHours(*hours, vm.Expose.MaxHours); err != nil {
		return err
	}

	cut, err := markerExists()
	if err != nil {
		return err
	}

	if cut {
		return fmt.Errorf("refusing to expose port %d: %w", port, expose.ErrVMCut)
	}

	unit := fmt.Sprintf("xena-expose@%d-%d.service", port, *hours)
	if err := units.Start(ctx, unit); err != nil {
		return fmt.Errorf("starting %s: %w", unit, err)
	}

	_, err = fmt.Fprintf(out, "exposed port %d to %s for %dh\n", port, vm.Expose.IPhoneAddress, *hours)

	return err
}

func runUnexpose(ctx context.Context, args []string, units unitStarter) error {
	if len(args) != 1 {
		return errUnexposeUsage
	}

	port, err := parsePort(args[0])
	if err != nil {
		return err
	}

	unit := fmt.Sprintf("xena-unexpose@%d.service", port)
	if err := units.Start(ctx, unit); err != nil {
		return fmt.Errorf("starting %s: %w", unit, err)
	}

	return nil
}

func parsePort(s string) (int, error) {
	port, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("parsing port %q: %w", s, expose.ErrInvalidPort)
	}

	if err := expose.ValidatePort(port); err != nil {
		return 0, err
	}

	return port, nil
}
