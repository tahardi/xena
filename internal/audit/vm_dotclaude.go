package audit

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vmexec"
)

const dotclaudeURL = "https://github.com/tahardi/dotclaude"

var (
	errNotCommitID = errors.New("not a commit id")

	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type VMDotclaude struct {
	cmd      Commander
	vm       vmexec.Runner
	recorded string
}

func NewVMDotclaude(cmd Commander, vm vmexec.Runner, recorded string) *VMDotclaude {
	return &VMDotclaude{cmd: cmd, vm: vm, recorded: recorded}
}

func (*VMDotclaude) Name() string {
	return "vm-dotclaude"
}

func (c *VMDotclaude) Run(ctx context.Context) ([]Finding, error) {
	out, err := vmGuard(ctx, c.vm, "dotclaude-commit")
	if errors.Is(err, errVMNotAnswering) {
		return nil, fmt.Errorf("reading the vm's dotclaude commit: %w: %w", err, ErrSkipped)
	}

	if err != nil {
		return []Finding{{
			Severity: logs.SeverityHigh,
			Message:  "the vm records no dotclaude commit in /etc/claude-code/dotclaude-commit",
			Fix:      "Run xena vm update to reinstall the shared config in the VM, then run xena audit again.",
		}}, nil
	}

	commit := strings.TrimSpace(string(out))
	if !commitPattern.MatchString(commit) {
		return []Finding{{
			Severity: logs.SeverityHigh,
			Message:  "the vm's /etc/claude-code/dotclaude-commit is not a commit id",
			Fix:      "Run xena vm update to reinstall the shared config in the VM, then run xena audit again.",
		}}, nil
	}

	main, err := c.resolveMain(ctx)
	if err != nil {
		return nil, err
	}

	if c.recorded != "" && commit != c.recorded {
		return []Finding{{
			Severity: logs.SeverityHigh,
			Message:  fmt.Sprintf("the vm runs dotclaude %s, but the desktop installed %s", commit, c.recorded),
			Fix:      "Something outside xena changed the VM's shared config; rebuild the VM with make vm-rebuild.",
		}}, nil
	}

	if commit != main {
		return []Finding{{
			Severity: logs.SeverityMedium,
			Message:  fmt.Sprintf("the vm runs dotclaude %s, behind main at %s", commit, main),
			Fix:      "Run xena vm update to install the shared config's main in the VM.",
		}}, nil
	}

	return []Finding{}, nil
}

func (c *VMDotclaude) resolveMain(ctx context.Context) (string, error) {
	out, err := c.cmd.Output(ctx, "git", "ls-remote", dotclaudeURL, "refs/heads/main")
	if err != nil {
		return "", fmt.Errorf("resolving dotclaude main: %w", err)
	}

	sha, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if !commitPattern.MatchString(sha) {
		return "", fmt.Errorf("resolving dotclaude main: %w", errNotCommitID)
	}

	return sha, nil
}
