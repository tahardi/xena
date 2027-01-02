package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/kill"
	"github.com/tahardi/xena/internal/secrets"
	"github.com/tahardi/xena/internal/vm"
)

const (
	killTimeout   = 15 * time.Second
	defaultVMName = "xena-dev"
)

var (
	errKillUsage = errors.New("usage: xena kill [--verify]")
	errNoVMName  = errors.New("no vm name")
)

func runKill(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("kill", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	verify := flags.Bool("verify", false, "only re-check that the tokens are rejected")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errKillUsage
	}

	client := &http.Client{Timeout: killTimeout}
	k := kill.Kill{
		Run:    kill.ExecCommand,
		VMName: killVMName(out),
		Load:   func(ctx context.Context) (github.App, []byte, error) { return loadKillInputs(ctx, client) },
		HTTP:   client,
		Out:    out,
	}

	if *verify {
		return k.Verify(ctx)
	}

	return k.Execute(ctx)
}

func killVMName(out io.Writer) string {
	cfg, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml"))
	if err == nil && cfg.Name != "" {
		return cfg.Name
	}

	if err == nil {
		err = errNoVMName
	}

	_, _ = fmt.Fprintf(out, "vm settings: FAILED: %v; pausing %s\n", err, defaultVMName)

	return defaultVMName
}

func loadKillInputs(ctx context.Context, client *http.Client) (github.App, []byte, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return github.App{}, nil, fmt.Errorf("building secrets store: %w", err)
	}

	bundle, err := store.All(ctx)
	if err != nil {
		return github.App{}, nil, fmt.Errorf("reading secrets: %w", err)
	}

	jira := slices.Clone(bundle[vm.JiraBotEntry])
	app, appErr := killApp(bundle[githubKeyRef], client)

	for _, v := range bundle {
		clear(v)
	}

	if appErr != nil {
		appErr = fmt.Errorf("loading github app key: %w", appErr)
	}

	var jiraErr error
	if len(jira) == 0 {
		jiraErr = fmt.Errorf("loading jira bot token: %w", secrets.ErrNotFound)
	}

	return app, jira, errors.Join(appErr, jiraErr)
}

func killApp(pem []byte, client *http.Client) (github.App, error) {
	if len(pem) == 0 {
		return github.App{}, secrets.ErrNotFound
	}

	key, err := github.ParseKey(pem)
	if err != nil {
		return github.App{}, err
	}

	cfg, err := github.LoadAppConfig(filepath.Join(config.ConfigDir(), "github-app.yaml"))
	if err != nil {
		return github.App{}, err
	}

	return github.App{
		ID:             cfg.AppID,
		InstallationID: cfg.InstallationID,
		Key:            key,
		API:            githubAPI,
		HTTP:           client,
	}, nil
}
