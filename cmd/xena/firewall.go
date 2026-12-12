package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/expose"
	"github.com/tahardi/xena/internal/firewall"
)

const (
	nftPath         = "/usr/sbin/nft"
	markerMode      = 0o644
	firewallCut     = "cut"
	firewallResume  = "resume"
	firewallReapply = "reapply"

	firewallExpose      = "expose"
	firewallUnexpose    = "unexpose"
	firewallUnexposeAll = "unexpose-all"
	exposeStateFile     = "exposed.yaml"
	verbWithValueArgs   = 2
)

var errFirewallUsage = errors.New(
	"usage: xena firewall cut|resume|reapply|unexpose-all, " +
		"xena firewall expose PORT-HOURS, or xena firewall unexpose PORT",
)

type firewallBackend interface {
	expose.Firewall
	Cut(ctx context.Context, vmAddr string) error
	Resume(ctx context.Context, vmAddr string) error
}

func runFirewall(ctx context.Context, args []string, logger *slog.Logger) error {
	return firewallCommand(ctx, args, firewall.NewFirewall(nftPath), logger)
}

func firewallCommand(ctx context.Context, args []string, fw firewallBackend, logger *slog.Logger) error {
	if !validFirewallArgs(args) {
		return errFirewallUsage
	}

	if args[0] == firewallReapply {
		cut, err := markerExists()
		if err != nil || !cut {
			return err
		}
	}

	vm, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml"))
	if err != nil {
		return err
	}

	switch args[0] {
	case firewallExpose:
		return exposePort(ctx, fw, vm, args[1], logger)
	case firewallUnexpose:
		return unexposePort(ctx, fw, vm, args[1], logger)
	case firewallUnexposeAll:
		return unexposeAll(ctx, fw, vm.Network.VMAddress, logger)
	default:
		return applyFirewall(ctx, fw, args[0], vm.Network.VMAddress, logger)
	}
}

func validFirewallArgs(args []string) bool {
	if len(args) == 0 {
		return false
	}

	switch args[0] {
	case firewallCut, firewallResume, firewallReapply, firewallUnexposeAll:
		return len(args) == 1
	case firewallExpose, firewallUnexpose:
		return len(args) == verbWithValueArgs
	default:
		return false
	}
}

func applyFirewall(
	ctx context.Context,
	fw firewallBackend,
	verb string,
	vmAddr string,
	logger *slog.Logger,
) error {
	switch verb {
	case firewallCut:
		return cutNetwork(ctx, fw, vmAddr, logger)
	case firewallReapply:
		return reapplyCut(ctx, fw, vmAddr, logger)
	default:
		return resumeNetwork(ctx, fw, vmAddr, logger)
	}
}

func markerExists() (bool, error) {
	_, err := os.Stat(config.CutMarker())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("checking cut marker: %w", err)
	}

	return true, nil
}

func cutNetwork(ctx context.Context, fw firewallBackend, vmAddr string, logger *slog.Logger) error {
	if err := fw.Cut(ctx, vmAddr); err != nil {
		return err
	}

	stamp := time.Now().UTC().Format(time.RFC3339) + "\n"
	// The marker holds no secret and must be world-readable so IsCut works without root.
	if err := os.WriteFile(config.CutMarker(), []byte(stamp), markerMode); err != nil { //nolint:gosec
		logger.ErrorContext(ctx, "vm network cut but cut marker not written", "error", err)
		return fmt.Errorf("writing cut marker: %w", err)
	}

	logger.InfoContext(ctx, "vm network cut")

	return unexposeAll(ctx, fw, vmAddr, logger)
}

func reapplyCut(ctx context.Context, fw firewallBackend, vmAddr string, logger *slog.Logger) error {
	if err := fw.Cut(ctx, vmAddr); err != nil {
		return err
	}

	logger.InfoContext(ctx, "vm network cut reapplied")

	return nil
}

func resumeNetwork(ctx context.Context, fw firewallBackend, vmAddr string, logger *slog.Logger) error {
	if err := fw.Resume(ctx, vmAddr); err != nil {
		return err
	}

	if err := os.Remove(config.CutMarker()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing cut marker: %w", err)
	}

	logger.InfoContext(ctx, "vm network resumed")

	return nil
}

func exposePort(ctx context.Context, fw firewallBackend, vm config.VM, instance string, logger *slog.Logger) error {
	port, hours, err := expose.ParseInstance(instance, vm.Expose.MaxHours)
	if err != nil {
		return err
	}

	from, err := netip.ParseAddr(vm.Expose.IPhoneAddress)
	if err != nil {
		return fmt.Errorf("parsing iphone address: %w", err)
	}

	vmAddr, err := netip.ParseAddr(vm.Network.VMAddress)
	if err != nil {
		return fmt.Errorf("parsing vm address: %w", err)
	}

	entry, err := newExposer(fw, from.String(), vmAddr.String(), vm.Expose.MaxHours).Open(ctx, port, hours)
	if err != nil {
		return err
	}

	logger.InfoContext(ctx, "vm port exposed", "port", entry.Port, "from", entry.From, "expires_at", entry.ExpiresAt)

	return nil
}

func unexposePort(ctx context.Context, fw firewallBackend, vm config.VM, arg string, logger *slog.Logger) error {
	port, err := parsePort(arg)
	if err != nil {
		return err
	}

	if err := newExposer(fw, "", vm.Network.VMAddress, 0).Close(ctx, port); err != nil {
		return err
	}

	logger.InfoContext(ctx, "vm port unexposed", "port", port)

	return nil
}

func unexposeAll(ctx context.Context, fw firewallBackend, vmAddr string, logger *slog.Logger) error {
	if err := newExposer(fw, "", vmAddr, 0).CloseAll(ctx); err != nil {
		return err
	}

	logger.InfoContext(ctx, "vm ports unexposed")

	return nil
}

func newExposer(fw firewallBackend, from, vmAddr string, maxHours int) *expose.Exposer {
	statePath := filepath.Join(config.ExposeStateDir(), exposeStateFile)

	return expose.NewExposer(fw, statePath, from, vmAddr, maxHours, time.Now)
}
