package main

import (
	"github.com/tahardi/xena/internal/audit"
	"github.com/tahardi/xena/internal/backup"
	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/inventory"
)

const githubAppConfig = "github-app"

type configFile struct {
	name  string
	load  func(path string) (any, error)
	fresh func() any
}

func configFiles() []configFile {
	return []configFile{
		{
			name:  "audit",
			load:  func(path string) (any, error) { return audit.LoadConfig(path) },
			fresh: func() any { return &audit.Config{} },
		},
		{
			name:  "backup",
			load:  func(path string) (any, error) { return backup.LoadConfig(path) },
			fresh: func() any { return &backup.Config{} },
		},
		{
			name:  "inventory",
			load:  func(path string) (any, error) { return inventory.Load(path) },
			fresh: func() any { return &inventory.Inventory{} },
		},
		{
			name:  githubAppConfig,
			load:  func(path string) (any, error) { return github.LoadAppConfig(path) },
			fresh: func() any { return &github.AppConfig{} },
		},
	}
}
