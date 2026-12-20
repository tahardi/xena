package vm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func (m *Machine) BuildScratch(ctx context.Context, client *http.Client, now time.Time) error {
	if _, err := os.Stat(m.dir); err != nil {
		return fmt.Errorf("checking vm dir: %w", err)
	}

	if err := m.resolveDotclaude(ctx); err != nil {
		return fmt.Errorf("building scratch vm: %w", err)
	}

	if err := m.DestroyScratch(ctx); err != nil {
		return fmt.Errorf("replacing scratch vm: %w", err)
	}

	base, err := m.fetchBaseImage(ctx, client)
	if err != nil {
		return fmt.Errorf("fetching image: %w", err)
	}

	prepared, err := m.prepareImage(ctx, client, base, now)
	if err != nil {
		return err
	}

	automationKey, err := m.throwawayKey(ctx)
	if err != nil {
		return fmt.Errorf("making throwaway key: %w", err)
	}

	if err = m.makeSeedISO(ctx, automationKey, now); err != nil {
		return fmt.Errorf("making seed iso: %w", err)
	}

	m.logger.Info("creating scratch vm disk", "path", m.DiskPath())

	size := strconv.Itoa(m.config.DiskGiB) + "G"
	if err = m.copyPlainImage(ctx, prepared, m.DiskPath(), size); err != nil {
		return fmt.Errorf("creating scratch disk: %w", err)
	}

	if err = m.defineDomain(ctx, m.DiskPath(), m.SeedPath(), false); err != nil {
		return err
	}

	if err = checkStartable(); err != nil {
		return err
	}

	m.logger.Info("starting scratch vm", "name", m.config.Name)

	if err = m.virt.StartDomain(ctx, m.config.Name); err != nil {
		return fmt.Errorf("starting scratch vm: %w", err)
	}

	m.logger.Info("scratch vm is on, waiting for first-boot setup", "name", m.config.Name)

	if err = m.WaitReady(ctx); err != nil {
		if errors.Is(err, ErrCloudInit) {
			return errors.Join(err, m.PinHostKey(ctx))
		}

		return err
	}

	if err = m.PinHostKey(ctx); err != nil {
		return err
	}

	m.logger.Info("scratch vm host key pinned", "path", m.knownHosts)

	return m.EjectSeed(ctx)
}

func (m *Machine) DestroyScratch(ctx context.Context) error {
	return m.removeDomainAndFiles(ctx)
}

func (m *Machine) throwawayKey(ctx context.Context) (string, error) {
	dir, err := os.MkdirTemp("", "xena-scratch-key-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	return m.makeAutomationKey(ctx, filepath.Join(dir, "automation_ed25519"))
}
