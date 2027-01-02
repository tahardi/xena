package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tahardi/xena/internal/health"
	"github.com/tahardi/xena/internal/secrets"
)

var (
	errNoCommand      = errors.New("no command")
	errUnknownCommand = errors.New("unknown command")
	version           = "dev"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], logger)
	stop()
	if err != nil {
		logger.Error("running xena", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return errNoCommand
	}
	switch args[0] {
	case "version":
		return runVersion(ctx, args[1:], os.Stdout, version, health.ExecCommand)
	case "secrets":
		store, err := secrets.NewDefaultStore()
		if err != nil {
			return fmt.Errorf("building secrets store: %w", err)
		}

		return runSecrets(ctx, store, args[1:], os.Stdin, os.Stdout)
	case "audit":
		return runAudit(ctx, args[1:], logger)
	case "firewall":
		return runFirewall(ctx, args[1:], logger)
	case "inventory":
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("finding home directory: %w", err)
		}

		return runInventory(ctx, args[1:], home, os.Stdout)
	case "rotate":
		return runRotate(ctx, args[1:], os.Stdin, os.Stdout)
	case "grant":
		return runGrant(ctx, args[1:], os.Stdin, os.Stdout)
	case "kill":
		return runKill(ctx, args[1:], os.Stdout)
	case "health":
		return runHealth(ctx, os.Stdout, defaultChecks(logger))
	case "guard":
		return runGuard(ctx, args[1:], logger)
	case "status":
		return runStatus(ctx, logger, args[1:], os.Stdout, defaultChecks(logger))
	case "vm":
		return runVM(ctx, args[1:], logger)
	case "memory":
		return runMemory(ctx, args[1:], logger)
	case "display":
		return runDisplayCmd(ctx, args[1:], logger)
	case "backup":
		return runBackup(ctx, args[1:], logger)
	case "config":
		out := os.Stdout
		os.Stdout = os.Stderr

		return runConfig(ctx, args[1:], newConfigDeps(out, logger))
	default:
		return fmt.Errorf("%w: %s", errUnknownCommand, args[0])
	}
}
