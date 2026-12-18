package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/secrets"
	"github.com/tahardi/xena/internal/tokend"
	"github.com/tahardi/xena/internal/vmexec"
)

const (
	githubAPI   = "https://api.github.com"
	httpTimeout = 30 * time.Second
	proxyHost   = "tokend-proxy"
	appKeyName  = "github-app-key"
	terminal    = "/dev/tty"
	lockedTitle = "GitHub token service stopped asking"
	lockedBody  = "No YubiKey touch came, so the VM has no GitHub token. " +
		"Run systemctl --user restart xena-tokend.service to ask again now, " +
		"or the service will try again by itself in about six hours."
)

func main() {
	useTerminal(terminal)

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], logger)
	stop()

	if err != nil {
		logger.Error("running xena-tokend", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	flags := flag.NewFlagSet("xena-tokend", flag.ContinueOnError)
	flags.SetOutput(os.Stdout)
	dryRun := flags.Bool("dry-run", false, "mint and revoke one token without touching the VM")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("parsing flags: %w", err)
	}

	cfg, err := github.LoadAppConfig(filepath.Join(config.ConfigDir(), "github-app.yaml"))
	if err != nil {
		return err
	}

	if *dryRun {
		return runDry(ctx, cfg, logger)
	}

	runner, err := vmexec.Default()
	if err != nil {
		return err
	}

	loop := &tokend.Loop{
		Unlock: func(ctx context.Context) (tokend.Minter, error) {
			app, err := unlock(ctx, cfg, os.Stdout, logger)
			if err != nil {
				return nil, err
			}
			return app, nil
		},
		Locked: func(ctx context.Context) { notifyLocked(ctx, logger) },
		Runner: runner,
		Now:    time.Now,
		Logger: logger,
		Wake:   wakeOnHangup(ctx),
	}

	return loop.Run(ctx)
}

func wakeOnHangup(ctx context.Context) <-chan struct{} {
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)

	wake := make(chan struct{}, 1)
	go func() {
		defer signal.Stop(hangup)

		for {
			select {
			case <-ctx.Done():
				return
			case <-hangup:
			}

			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()

	return wake
}

func runDry(ctx context.Context, cfg github.AppConfig, logger *slog.Logger) error {
	app, err := unlock(ctx, cfg, os.Stdout, logger)
	if err != nil {
		return err
	}

	tok, err := app.InstallationToken(ctx)
	if err != nil {
		return err
	}

	_, printErr := fmt.Fprintf(os.Stdout, "token expires at %s\n", tok.ExpiresAt.Format(time.RFC3339))

	if err := github.RevokeToken(ctx, app.API, tok.Value, app.HTTP); err != nil {
		return errors.Join(printErr, err)
	}

	if printErr != nil {
		return printErr
	}

	_, err = fmt.Fprintln(os.Stdout, "token revoked")
	return err
}

func notifyLocked(ctx context.Context, logger *slog.Logger) {
	desktop := notify.Desktop{Run: notify.ExecRun}
	if err := desktop.Show(ctx, lockedTitle, lockedBody, true); err != nil {
		logger.Warn("sending locked notification", "error", err)
	}
}

func useTerminal(path string) {
	tty, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}

	os.Stdout, os.Stderr = tty, tty
}

func unlock(ctx context.Context, cfg github.AppConfig, out io.Writer, logger *slog.Logger) (github.App, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return github.App{}, fmt.Errorf("building secrets store: %w", err)
	}

	store.Prompt = nil

	_, _ = fmt.Fprintln(out, "touch your YubiKey to unlock the GitHub token service")

	desktop := notify.Desktop{Run: notify.ExecRun}
	if err := desktop.Show(ctx, "Touch your YubiKey", "to unlock the GitHub token service", false); err != nil {
		logger.Warn("sending desktop notification", "error", err)
	}

	pemKey, err := store.Get(ctx, appKeyName)
	if err != nil {
		return github.App{}, err
	}

	key, err := github.ParseKey(pemKey)
	if err != nil {
		return github.App{}, err
	}

	return github.App{
		ID:             cfg.AppID,
		InstallationID: cfg.InstallationID,
		Key:            key,
		API:            githubAPI,
		HTTP:           tokendClient(),
	}, nil
}

func tokendClient() *http.Client {
	return &http.Client{
		Timeout: httpTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxyHost}),
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", config.TokendSocket())
			},
		},
	}
}
