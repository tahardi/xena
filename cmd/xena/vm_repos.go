package main

import (
	"path/filepath"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/github"
)

func appRepos(app github.AppConfig) []string {
	repos := make([]string, 0, len(app.Repos))
	for _, name := range app.Repos {
		repos = append(repos, "tahardi/"+name)
	}

	return repos
}

func loadVMConfig() (config.VM, error) {
	cfg, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml"))
	if err != nil {
		return config.VM{}, err
	}

	app, err := github.LoadAppConfig(filepath.Join(config.ConfigDir(), "github-app.yaml"))
	if err != nil {
		return config.VM{}, err
	}

	cfg.Repos = appRepos(app)
	return cfg, nil
}
