package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/secrets"
	"github.com/tahardi/xena/internal/vm"
	"github.com/tahardi/xena/internal/vmexec"
)

const (
	vmPollEvery  = 5 * time.Second
	snapshotArgs = 2
	scratchArgs  = 2
	commitArgs   = 2
)

var (
	errMissingSnapshotName = errors.New("missing snapshot name")
	errMissingCommit       = errors.New("missing commit")
	errUnexpectedArgument  = errors.New("unexpected argument")
)

var vmIn io.Reader = os.Stdin

func runVM(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: vm", errUnknownCommand)
	}

	sub := args[0]
	switch sub {
	case "ssh":
		return runVMShell(ctx, defaultVMShellDeps(logger), vmSSHConfigPath(), args[1:])
	case "copy":
		return runVMCopy(ctx, defaultVMShellDeps(logger), vmSSHConfigPath(), args[1:])
	case "build", "start", "stop", "destroy":
	case "provision", "rebuild", "check", "update", "logs", "up":
		if len(args) != 1 {
			return fmt.Errorf("checking arguments: %w: %s", errUnexpectedArgument, args[1])
		}
	case "snapshot", "restore":
		if len(args) != snapshotArgs {
			return fmt.Errorf("checking arguments: %w", errMissingSnapshotName)
		}
	case "scratch":
		if len(args) != scratchArgs || (args[1] != "build" && args[1] != "destroy") {
			return fmt.Errorf("%w: vm %s", errUnknownCommand, strings.Join(args, " "))
		}
	case "instructions":
		if len(args) < commitArgs {
			return fmt.Errorf("checking arguments: %w", errMissingCommit)
		}

		if len(args) > commitArgs {
			return fmt.Errorf("checking arguments: %w: %s", errUnexpectedArgument, args[commitArgs])
		}
	default:
		return fmt.Errorf("%w: vm %s", errUnknownCommand, sub)
	}

	consentKey := sub
	if sub == "scratch" {
		consentKey = sub + " " + args[1]
	}

	if err := consent(os.Stderr, vmIn, consentKey); err != nil {
		return err
	}

	cfg, err := config.LoadVM(filepath.Join(config.RepoConfigDir(), "vm.yaml"))
	if err != nil {
		return err
	}

	if sub == "scratch" {
		return runScratch(ctx, cfg, args[1], logger)
	}

	if sub == "build" || sub == "rebuild" {
		return runBuild(ctx, sub, cfg, logger)
	}

	m, err := newMachine(cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = m.Close() }()

	switch sub {
	case "provision":
		err = provisionVM(ctx, m, cfg, nil, logger)
	case "start":
		err = m.Start(ctx)
	case "up":
		var state string
		state, err = m.Up(ctx)
		if err == nil && state == vm.StateRunning {
			_, _ = fmt.Fprintln(os.Stdout, "vm already running")
		}

		if err == nil {
			refreshMaple(ctx, cfg.Repos, logger)
		}
	case "stop":
		syncBeforeStop(ctx, m, newStopPuller(logger), os.Stderr, stopSyncTimeout)
		err = m.Stop(ctx)
	case "destroy":
		err = m.Destroy(ctx)
	case "snapshot":
		err = m.Snapshot(ctx, args[1])
	case "restore":
		err = m.Restore(ctx, args[1])
	case "check":
		detail, checkErr := m.CheckRecipe(ctx)
		err = printVMRecipe(os.Stdout, detail, checkErr)
	case "update":
		if updateErr := m.Update(ctx, os.Stdout); updateErr != nil {
			err = escapedError{err: updateErr}
			break
		}

		runner, runnerErr := vmexec.Default()
		if runnerErr != nil {
			err = fmt.Errorf("building vm runner: %w", runnerErr)
			break
		}

		if refreshErr := m.RefreshMaple(ctx, runner, cfg.Repos, os.Stderr); refreshErr != nil {
			err = escapedError{err: fmt.Errorf("updating vm: %w", refreshErr)}
		}
	case "instructions":
		if installErr := m.InstallInstructions(ctx, args[1], os.Stdout); installErr != nil {
			err = escapedError{err: installErr}
		}
	case "logs":
		err = printVMLogs(ctx, m, os.Stdout)
	}
	if err != nil {
		return err
	}

	logger.Info("vm command finished", "command", sub)
	return nil
}

func runBuild(ctx context.Context, sub string, cfg config.VM, logger *slog.Logger) error {
	store, err := newBuildStore(logger)
	if err != nil {
		return err
	}
	defer store.Close()

	m, err := newMachineWithStore(cfg, store, logger)
	if err != nil {
		return err
	}
	defer func() { _ = m.Close() }()

	if sub == "build" {
		if err = m.CheckBuildable(ctx); err != nil {
			return err
		}
	}

	if err = store.Load(ctx, vm.JiraBotEntry); err != nil {
		return err
	}

	if sub == "build" {
		err = buildVM(ctx, m, cfg, store, logger)
	} else {
		err = rebuildVM(ctx, m, cfg, store, logger)
	}
	if err != nil {
		return err
	}

	logger.Info("vm command finished", "command", sub)
	return nil
}

func newBuildStore(logger *slog.Logger) (*preloadStore, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return nil, fmt.Errorf("building secrets store: %w", err)
	}

	store.Prompt = nil
	desktop := notify.Desktop{Run: notify.ExecRun}

	announce := func(ctx context.Context) {
		announceTouch(ctx, desktop, os.Stderr, logger, "unlock your secrets for the build")
	}

	return newPreloadStore(store, announce), nil
}

func printVMRecipe(out io.Writer, detail string, err error) error {
	if err != nil && !errors.Is(err, vm.ErrStale) {
		return err
	}

	_, err = fmt.Fprintf(out, "vm recipe: %s\n", detail)
	return err
}

func vmSSHConfigPath() string {
	return filepath.Join(config.ConfigDir(), "ssh_config")
}

func newMachine(cfg config.VM, logger *slog.Logger) (*vm.Machine, error) {
	store, err := newDiskKeyStore(logger)
	if err != nil {
		return nil, err
	}

	return newMachineWithStore(cfg, store, logger)
}

func newMachineWithStore(cfg config.VM, store vm.SecretStore, logger *slog.Logger) (*vm.Machine, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("finding home directory: %w", err)
	}

	keys := touchKeyPaths(home)

	return vm.NewMachine(
		cfg,
		config.VMDir(),
		filepath.Join(config.ConfigDir(), "known_hosts"),
		keys[0],
		keys[1],
		keys[2],
		store,
		newTokendRotator(os.Stderr),
		vmPollEvery,
		logger,
	), nil
}

func touchKeyPaths(home string) [3]string {
	return [3]string{
		filepath.Join(home, ".ssh", "id_ed25519_sk.pub"),
		filepath.Join(home, ".ssh", "id_ed25519_sk_backup.pub"),
		filepath.Join(home, ".ssh", "id_ed25519_sk_carry.pub"),
	}
}

func buildVM(ctx context.Context, m *vm.Machine, cfg config.VM, jira vm.SecretStore, logger *slog.Logger) error {
	start := time.Now()

	phases, err := m.Build(ctx, &http.Client{}, start)
	if err != nil {
		return err
	}

	provisionStart := time.Now()
	if err = provisionVM(ctx, m, cfg, jira, logger); err != nil {
		return err
	}

	phases = append(phases, vm.Phase{Name: "provision", Took: time.Since(provisionStart)})

	return writeBuildTimes(os.Stdout, time.Since(start), phases)
}

func rebuildVM(ctx context.Context, m *vm.Machine, cfg config.VM, jira vm.SecretStore, logger *slog.Logger) error {
	syncBeforeStop(ctx, m, newStopPuller(logger), os.Stderr, stopSyncTimeout)

	if err := m.Stop(ctx); err != nil {
		return err
	}

	if err := m.Destroy(ctx); err != nil {
		return err
	}

	return buildVM(ctx, m, cfg, jira, logger)
}

func provisionVM(ctx context.Context, m *vm.Machine, cfg config.VM, jira vm.SecretStore, logger *slog.Logger) error {
	state, err := m.State(ctx)
	if err != nil {
		return fmt.Errorf("provisioning vm: %w", err)
	}

	if state != vm.StateRunning {
		return fmt.Errorf("provisioning vm: %w: %s", vm.ErrNotRunning, state)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("finding home directory: %w", err)
	}

	sshConfig := vmSSHConfigPath()
	err = vm.WriteSSHConfig(
		sshConfig,
		vm.SSHHost,
		cfg.Network.VMAddress,
		filepath.Join(home, ".ssh", "id_ed25519_sk"),
		filepath.Join(config.ConfigDir(), "known_hosts"),
		config.ConfigDir(),
	)
	if err != nil {
		return err
	}

	agent, err := vmexec.Default()
	if err != nil {
		return fmt.Errorf("building vm runner: %w", err)
	}

	var restorer vm.MemoryRestorer
	if _, err = os.Stat(filepath.Join(config.StateDir(), "memory", "reviewed")); err == nil {
		deps, err := defaultMemoryDeps(logger)
		if err != nil {
			return err
		}

		restorer = newMemorySync(deps)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking reviewed memory: %w", err)
	}

	if jira == nil {
		jira, err = newSecretTouchStore("read the Jira bot token", logger)
		if err != nil {
			return err
		}
	}

	p := vm.NewProvisioner(cfg, sshConfig, agent, jira, restorer, os.Stderr, vmPollEvery, logger)
	return p.Provision(ctx)
}

func newDiskKeyStore(logger *slog.Logger) (*secrets.Agent, error) {
	return newSecretTouchStore("unlock the VM disk", logger)
}

func newSecretTouchStore(reason string, logger *slog.Logger) (*secrets.Agent, error) {
	store, err := secrets.NewDefaultStore()
	if err != nil {
		return nil, fmt.Errorf("building secrets store: %w", err)
	}

	store.Prompt = nil

	fallback := newTouchStore(store, notify.Desktop{Run: notify.ExecRun}, reason, os.Stderr, logger)

	return secrets.NewAgent(config.SecretsSocket(), fallback, os.Stderr), nil
}

func refreshMaple(ctx context.Context, repos []string, logger *slog.Logger) {
	err := func() error {
		runner, err := vmexec.Default()
		if err != nil {
			return err
		}

		pushErr := vm.PushMapleConfig(ctx, runner, config.MapleConfig(), config.MapleVMConfig(), os.Stderr, logger)
		cloneErr := vm.CloneRepos(ctx, runner, repos, config.MapleConfig(), os.Stderr, logger)

		return errors.Join(pushErr, cloneErr)
	}()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "refreshing the VM's Maple config and repos: %v\n", err)
	}
}
