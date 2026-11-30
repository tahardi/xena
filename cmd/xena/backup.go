package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/backup"
	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/secrets"
)

const (
	restoreArgs = 2
	verifyArgs  = 1
)

var errBackupArgs = errors.New("wrong number of arguments")

type backupDeps struct {
	Age            string
	RecipientsFile string
	IdentityFile   string
	ConfigFile     string
	Sources        []backup.Source
	MountInfo      string
	Out            io.Writer
	Prompt         io.Writer
	Desktop        touchShower
	Now            func() time.Time
	Logger         *slog.Logger
}

func runBackup(ctx context.Context, args []string, logger *slog.Logger) error {
	deps, err := defaultBackupDeps(logger)
	if err != nil {
		return err
	}

	return runBackupWith(ctx, args, deps)
}

func defaultBackupDeps(logger *slog.Logger) (backupDeps, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return backupDeps{}, fmt.Errorf("building secrets store: %w", err)
	}

	return backupDeps{
		Age:            store.Age,
		RecipientsFile: store.RecipientsFile,
		IdentityFile:   store.IdentityFile,
		ConfigFile:     filepath.Join(config.ConfigDir(), "backup.yaml"),
		Sources: []backup.Source{
			{Name: "secrets", Dir: store.Dir},
			{Name: "config", Dir: config.ConfigDir()},
			{Name: "state", Dir: config.StateDir()},
			{Name: "proxy", Dir: config.ProxyStateDir()},
			{Name: "watch", Dir: config.WatchStateDir()},
			{Name: "desktop", Dir: config.GatewayLogDir()},
		},
		MountInfo: "/proc/self/mountinfo",
		Out:       os.Stdout,
		Prompt:    os.Stderr,
		Desktop:   notify.Desktop{Run: notify.ExecRun},
		Now:       time.Now,
		Logger:    logger,
	}, nil
}

func runBackupWith(ctx context.Context, args []string, deps backupDeps) error {
	if err := dispatchBackup(ctx, args, deps); err != nil {
		return escapedError{err: err}
	}

	return nil
}

func dispatchBackup(ctx context.Context, args []string, deps backupDeps) error {
	if len(args) == 0 {
		return backupRun(ctx, deps)
	}

	switch args[0] {
	case "restore":
		return backupRestore(ctx, args[1:], deps)
	case "verify":
		return backupVerify(ctx, args[1:], deps)
	default:
		return fmt.Errorf("%w: backup %s", errUnknownCommand, args[0])
	}
}

func backupRun(ctx context.Context, deps backupDeps) error {
	cfg, err := backup.LoadConfig(deps.ConfigFile)
	if errors.Is(err, fs.ErrNotExist) {
		deps.Logger.Info("skipping backup: no backup config", "path", deps.ConfigFile)
		return nil
	}

	if err != nil {
		return err
	}

	b := backup.Backup{
		Age:            deps.Age,
		RecipientsFile: deps.RecipientsFile,
		Sources:        deps.Sources,
		Mount:          cfg.Mount,
		MountInfo:      deps.MountInfo,
		Now:            deps.Now,
		Logger:         deps.Logger,
	}

	archive, err := b.Run(ctx)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintln(deps.Out, archive); err != nil {
		return err
	}

	deleted, err := backup.Prune(filepath.Dir(archive))
	if err != nil {
		return err
	}

	for _, name := range deleted {
		if _, err := fmt.Fprintf(deps.Out, "deleted %s\n", name); err != nil {
			return err
		}
	}

	return nil
}

func backupRestore(ctx context.Context, args []string, deps backupDeps) error {
	paths, identity, err := parseBackupArgs("backup restore", args, restoreArgs, deps.IdentityFile)
	if err != nil {
		return err
	}

	announceTouch(ctx, deps.Desktop, deps.Prompt, deps.Logger, "restore a backup")

	if err := backup.Restore(ctx, deps.Age, identity, paths[0], paths[1]); err != nil {
		return err
	}

	_, err = fmt.Fprintf(deps.Out, "restored %s into %s\n", paths[0], paths[1])
	return err
}

func backupVerify(ctx context.Context, args []string, deps backupDeps) error {
	paths, identity, err := parseBackupArgs("backup verify", args, verifyArgs, deps.IdentityFile)
	if err != nil {
		return err
	}

	announceTouch(ctx, deps.Desktop, deps.Prompt, deps.Logger, "verify a backup")

	if err := backup.Verify(ctx, deps.Age, identity, paths[0]); err != nil {
		return err
	}

	_, err = fmt.Fprintf(deps.Out, "verified %s\n", paths[0])
	return err
}

func parseBackupArgs(name string, args []string, want int, identity string) ([]string, string, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	file := flags.String("identity", identity, "age identity file that decrypts the archive")

	var paths []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, "", fmt.Errorf("parsing %s flags: %w", name, err)
		}

		if flags.NArg() == 0 {
			break
		}

		paths = append(paths, flags.Arg(0))
		args = flags.Args()[1:]
	}

	if len(paths) != want {
		return nil, "", fmt.Errorf("reading %s arguments: %w", name, errBackupArgs)
	}

	return paths, *file, nil
}
