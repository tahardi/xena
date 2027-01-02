package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/kill"
	"github.com/tahardi/xena/internal/secrets"
)

const (
	killTimeout   = 15 * time.Second
	defaultVMName = "xena-dev"
	jiraBotRef    = "jira-bot-token"
)

var (
	errKillUsage   = errors.New("usage: xena kill [--verify]")
	errMissingJira = errors.New("missing JIRA_SITE, JIRA_EMAIL, or JIRA_TOKEN")
)

func runKill(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("kill", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	verify := flags.Bool("verify", false, "only re-check that the tokens are rejected")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errKillUsage
	}

	vmName := defaultVMName
	if vm, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml")); err == nil && vm.Name != "" {
		vmName = vm.Name
	}

	client := &http.Client{Timeout: killTimeout}
	k := kill.Kill{
		Run:    kill.ExecCommand,
		VMName: vmName,
		Load:   func(ctx context.Context) (github.App, kill.JiraBot, error) { return loadKillInputs(ctx, client) },
		HTTP:   client,
		Out:    out,
	}

	if *verify {
		return k.Verify(ctx)
	}

	return k.Execute(ctx)
}

func loadKillInputs(ctx context.Context, client *http.Client) (github.App, kill.JiraBot, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return github.App{}, kill.JiraBot{}, fmt.Errorf("building secrets store: %w", err)
	}

	bundle, err := store.All(ctx)
	if err != nil {
		return github.App{}, kill.JiraBot{}, fmt.Errorf("reading secrets: %w", err)
	}

	defer func() {
		for _, v := range bundle {
			clear(v)
		}
	}()

	app, appErr := killApp(bundle[githubKeyRef], client)
	if appErr != nil {
		appErr = fmt.Errorf("loading github app key: %w", appErr)
	}

	bot, jiraErr := jiraBot(bundle[jiraBotRef])
	if jiraErr != nil {
		jiraErr = fmt.Errorf("loading jira bot config: %w", jiraErr)
	}

	return app, bot, errors.Join(appErr, jiraErr)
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

func jiraBot(env []byte) (kill.JiraBot, error) {
	values := map[string]string{}
	for line := range strings.Lines(string(env)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[k] = v
		}
	}

	bot := kill.JiraBot{Site: values["JIRA_SITE"], Email: values["JIRA_EMAIL"], Token: values["JIRA_TOKEN"]}
	if bot.Site == "" || bot.Email == "" || bot.Token == "" {
		return kill.JiraBot{}, errMissingJira
	}

	return bot, nil
}
