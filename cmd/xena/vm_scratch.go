package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/vm"
)

func runScratch(ctx context.Context, cfg config.VM, verb string, logger *slog.Logger) error {
	scratch, err := cfg.ScratchVM()
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("finding home directory: %w", err)
	}

	knownHosts := filepath.Join(config.ConfigDir(), "scratch_known_hosts")
	m := vm.NewMachine(
		scratch,
		config.VMDir(),
		knownHosts,
		filepath.Join(home, ".ssh", "id_ed25519_sk.pub"),
		filepath.Join(home, ".ssh", "id_ed25519_sk_backup.pub"),
		filepath.Join(home, ".ssh", "id_ed25519_sk_carry.pub"),
		nil,
		nil,
		vmPollEvery,
		logger,
	)
	defer func() { _ = m.Close() }()

	if verb == "destroy" {
		return m.DestroyScratch(ctx)
	}

	sshConfig := filepath.Join(config.ConfigDir(), "scratch_ssh_config")
	err = vm.WriteSSHConfig(
		sshConfig,
		scratch.Name,
		scratch.Network.VMAddress,
		filepath.Join(home, ".ssh", "id_ed25519_sk"),
		knownHosts,
		config.ConfigDir(),
	)
	if err != nil {
		return err
	}

	start := time.Now()
	if err = m.BuildScratch(ctx, &http.Client{}, start); err != nil {
		return err
	}

	_, err = fmt.Fprintf(
		os.Stdout,
		"scratch vm ready in %s; log in with ssh -F %s %s\n",
		time.Since(start).Round(time.Second),
		sshConfig,
		scratch.Name,
	)

	return err
}
