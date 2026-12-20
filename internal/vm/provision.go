package vm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/agent"
	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/memory"
	"github.com/tahardi/xena/internal/vmexec"
)

const SSHHost = "xena-dev"

const (
	tokenAttempts = 60
	vmHome        = "/home/dev"
	JiraBotEntry  = "jira-bot-token"
	jiraVMSecret  = "jira-token"
	memoryExists  = 3
	freshMarker   = "vm-fresh"
	touchText     = "touch your YubiKey to open the SSH session to the VM for the Claude login"
	loginText     = "Log in to Claude in the VM: type /login, choose your Claude subscription, " +
		"open the link on this desktop, check that the consent screen names Claude Code, paste the code, " +
		"then type /exit."
	waitText = "starting the GitHub token service: take your finger off the YubiKey and touch it when the " +
		"desktop notification asks; if a touch does nothing, wait for the next notification"
	wakeText = "asking the running GitHub token service for a token: if it asks for a touch, take your finger " +
		"off the YubiKey and touch it when the desktop notification asks"
)

var (
	ErrInvalidAddress = errors.New("invalid address")
	ErrWrongVersion   = errors.New("wrong claude code version")
	ErrNotLoggedIn    = errors.New("claude not logged in")
	ErrUsedVM         = errors.New("vm has already been logged in")
	ErrInvalidRepo    = errors.New("invalid repo")

	errAgentNotOK = errors.New("vm agent did not answer ok")
)

type MemoryRestorer interface {
	Restore(ctx context.Context, reviewed bool) error
}

type interactiveFunc func(ctx context.Context, name string, args ...string) error

type Provisioner struct {
	config      config.VM
	sshConfig   string
	agent       vmexec.Runner
	secrets     SecretStore
	restorer    MemoryRestorer
	out         io.Writer
	pollEvery   time.Duration
	logger      *slog.Logger
	run         execFunc
	interactive interactiveFunc
}

func WriteSSHConfig(path, host, addr, identity, knownHosts, controlDir string) error {
	if !isIPv4(addr) {
		return fmt.Errorf("checking vm address %q: %w", addr, ErrInvalidAddress)
	}

	lines := []string{
		"Host " + host,
		"  HostName " + addr,
		"  User dev",
		"  IdentityFile " + identity,
		"  IdentitiesOnly yes",
		"  UserKnownHostsFile " + knownHosts,
		"  StrictHostKeyChecking yes",
		"  ForwardX11 no",
		"  ForwardAgent no",
		"  ControlMaster auto",
		"  ControlPath " + filepath.Join(controlDir, "ssh-%C"),
		"  ControlPersist 10m",
	}

	if err := os.MkdirAll(filepath.Dir(path), privateDir); err != nil {
		return fmt.Errorf("writing ssh config: %w", err)
	}

	content := []byte(strings.Join(lines, "\n") + "\n")
	if err := config.WriteAtomic(path, content, privateFile); err != nil {
		return fmt.Errorf("writing ssh config: %w", err)
	}

	return nil
}

func NewProvisioner(
	cfg config.VM,
	sshConfig string,
	agent vmexec.Runner,
	secrets SecretStore,
	restorer MemoryRestorer,
	out io.Writer,
	pollEvery time.Duration,
	logger *slog.Logger,
) *Provisioner {
	return &Provisioner{
		config:      cfg,
		sshConfig:   sshConfig,
		agent:       agent,
		secrets:     secrets,
		restorer:    restorer,
		out:         out,
		pollEvery:   pollEvery,
		logger:      logger,
		run:         runCommand,
		interactive: runInteractive,
	}
}

func (p *Provisioner) Provision(ctx context.Context) error {
	if err := validateRepos(p.config.Repos); err != nil {
		return err
	}

	p.closeMaster(ctx)
	defer p.closeMaster(ctx)

	reply, err := p.agent.Run(ctx, "health", nil, nil)
	if err != nil {
		return fmt.Errorf("checking vm health: %w", err)
	}

	if strings.TrimSpace(string(reply)) != "ok" {
		return fmt.Errorf("checking vm health: %w", errAgentNotOK)
	}

	steps := []func(context.Context) error{
		p.checkClaudeCode,
		p.pushGitHubToken,
		p.pushJiraToken,
		p.pushMapleConfig,
		p.cloneRepos,
		p.restoreMemory,
		p.login,
	}
	for _, step := range steps {
		if err = step(ctx); err != nil {
			return err
		}
	}

	return nil
}

func (p *Provisioner) checkClaudeCode(ctx context.Context) error {
	out, err := p.agent.Run(ctx, "claude-version", nil, nil)
	if err != nil {
		return fmt.Errorf("checking claude code: %w", err)
	}

	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if version != p.config.ClaudeCodeVersion {
		return fmt.Errorf(
			"checking claude code: %w: got %q, want %q",
			ErrWrongVersion,
			version,
			p.config.ClaudeCodeVersion,
		)
	}

	if _, err = p.agent.Run(ctx, "hooks-check", nil, nil); err != nil {
		return fmt.Errorf("checking managed settings hooks: %w", err)
	}

	return nil
}

func (p *Provisioner) pushGitHubToken(ctx context.Context) error {
	p.logger.Info("asking the token daemon to push a fresh github token")

	if _, err := p.agent.Run(ctx, "token-clear", nil, nil); err != nil {
		return fmt.Errorf("pushing github token: %w", err)
	}

	if err := p.refreshTokenDaemon(ctx); err != nil {
		return err
	}

	var lastErr error
	for i := range tokenAttempts {
		if i == tokenAttempts/2 {
			p.logger.Info("github token not pushed yet, asking the token daemon once more")

			if err := p.refreshTokenDaemon(ctx); err != nil {
				return err
			}
		}

		if _, lastErr = p.agent.Run(ctx, "token-ready", nil, nil); lastErr == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("pushing github token: %w", ctx.Err())
		case <-time.After(p.pollEvery):
		}
	}

	return fmt.Errorf("pushing github token: %w: last error: %w", ErrTimeout, lastErr)
}

func (p *Provisioner) refreshTokenDaemon(ctx context.Context) error {
	unit := config.TokendUnit()

	state, err := p.run(ctx, nil, "systemctl", "--user", "is-active", unit)
	if err == nil && strings.TrimSpace(string(state)) == "active" {
		p.logger.Info("signalling the running token daemon to push a token")

		_, _ = fmt.Fprintln(p.out, wakeText)

		if _, err := p.run(ctx, nil, "systemctl", "--user", "kill", "--kill-whom=main", "-s", "HUP", unit); err != nil {
			return fmt.Errorf("pushing github token: %w", err)
		}

		return nil
	}

	p.logger.Info("restarting the token daemon because it is not running", "state", strings.TrimSpace(string(state)))

	_, _ = fmt.Fprintln(p.out, waitText)

	if _, err := p.run(ctx, nil, "systemctl", "--user", "restart", unit); err != nil {
		return fmt.Errorf("pushing github token: %w", err)
	}

	return nil
}

func (p *Provisioner) pushJiraToken(ctx context.Context) error {
	env, err := p.secrets.Get(ctx, JiraBotEntry)
	if err != nil {
		return fmt.Errorf("reading jira bot token: %w", err)
	}

	defer clear(env)

	if _, err = p.agent.Run(ctx, "secret-put", []string{jiraVMSecret}, bytes.NewReader(env)); err != nil {
		return fmt.Errorf("pushing jira token: %w", err)
	}

	return nil
}

func (p *Provisioner) pushMapleConfig(ctx context.Context) error {
	return PushMapleConfig(ctx, p.agent, config.MapleConfig(), config.MapleVMConfig(), p.out, p.logger)
}

func (p *Provisioner) cloneRepos(ctx context.Context) error {
	for _, repo := range p.config.Repos {
		p.logger.Info("cloning repo", "repo", repo)

		if _, err := p.agent.Run(ctx, "repo-clone", []string{repo}, nil); err != nil {
			return fmt.Errorf("cloning %s: %w", repo, err)
		}
	}

	return nil
}

func validateRepos(repos []string) error {
	for _, repo := range repos {
		if !agent.IsRepoName(repo) {
			return fmt.Errorf("checking repo %q: %w", repo, ErrInvalidRepo)
		}
	}

	return nil
}

func repoDest(repo string) string {
	return vmHome + "/Documents/code/" + strings.TrimPrefix(repo, "tahardi/")
}

func (p *Provisioner) restoreMemory(ctx context.Context) error {
	if p.restorer == nil {
		p.logger.Info("no reviewed memory on this desktop, skipping restore")
		return nil
	}

	err := p.restorer.Restore(ctx, true)
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == memoryExists {
		p.logger.Info("memory already in the vm, skipping restore")
		return nil
	}

	if errors.Is(err, memory.ErrNoMemoryCopy) {
		p.logger.Info("reviewed memory copy is empty, skipping restore")
		return nil
	}

	if err != nil {
		return fmt.Errorf("restoring memory: %w", err)
	}

	return nil
}

func (p *Provisioner) login(ctx context.Context) error {
	if _, err := p.agent.Run(ctx, "login-check", nil, nil); err == nil {
		p.logger.Info("claude already logged in, skipping login")
		return clearFresh()
	}

	if _, err := os.Stat(freshPath()); err != nil {
		return fmt.Errorf("logging in to claude: %w: run make vm-rebuild", ErrUsedVM)
	}

	_, _ = fmt.Fprintln(p.out, loginText)
	_, _ = fmt.Fprintln(p.out, touchText)

	if err := p.interactive(ctx, "ssh", "-F", p.sshConfig, "-t", SSHHost, "--", "claude"); err != nil {
		return fmt.Errorf("logging in to claude: %w", err)
	}

	if _, err := p.agent.Run(ctx, "login-check", nil, nil); err != nil {
		return fmt.Errorf("logging in to claude: %w: %w", ErrNotLoggedIn, err)
	}

	return clearFresh()
}

func freshPath() string {
	return filepath.Join(config.StateDir(), freshMarker)
}

func markFresh(now time.Time) error {
	if err := os.MkdirAll(config.StateDir(), privateDir); err != nil {
		return err
	}

	return config.WriteAtomic(freshPath(), []byte(now.Format(time.RFC3339)+"\n"), privateFile)
}

func clearFresh() error {
	if err := removeIfExists(freshPath()); err != nil {
		return fmt.Errorf("clearing the fresh vm marker: %w", err)
	}

	return nil
}

func (p *Provisioner) closeMaster(ctx context.Context) {
	_, _ = p.run(context.WithoutCancel(ctx), nil, "ssh", "-F", p.sshConfig, "-O", "exit", SSHHost)
}

func runInteractive(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("running %s: %w", name, err)
	}

	return nil
}
