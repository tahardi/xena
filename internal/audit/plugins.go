package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vmexec"
)

const (
	vmDotclaudeDir = "/usr/local/share/dotclaude"
	maxPluginItems = 100
	maxOutputShown = 200
	vmRebuildHint  = "the vm may lack python3-yaml, which a rebuild with make vm-rebuild installs"
)

var errEmptyReport = errors.New("the plugin checker printed nothing")

type pluginReport struct {
	Drift    []pluginItem `json:"drift"`
	Warnings []pluginItem `json:"warnings"`
}

type pluginItem struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Want string `json:"want"`
	Got  string `json:"got"`
}

type Plugins struct {
	cmd       Commander
	vm        vmexec.Runner
	dotclaude string
}

func NewPlugins(cmd Commander, vm vmexec.Runner, dotclaude string) *Plugins {
	return &Plugins{cmd: cmd, vm: vm, dotclaude: dotclaude}
}

func (*Plugins) Name() string {
	return "plugins"
}

func (p *Plugins) Run(ctx context.Context) ([]Finding, error) {
	if p.dotclaude == "" {
		return nil, fmt.Errorf("reading desktop plugins: dotclaude is not set in audit.yaml: %w", ErrSkipped)
	}

	checker := filepath.Join(p.dotclaude, "scripts", "check_plugins.py")
	allowlist := filepath.Join(p.dotclaude, "plugins.yaml")

	out, err := p.cmd.Output(ctx, "python3", checker, "--allowlist", allowlist, "--scope", "desktop")
	if err != nil && len(bytes.TrimSpace(out)) == 0 {
		return nil, fmt.Errorf("reading desktop plugins: %w: %w", err, ErrSkipped)
	}

	findings, err := pluginFindings("desktop", out, pluginFix(p.dotclaude, "desktop"))
	if err != nil {
		return nil, fmt.Errorf("parsing desktop plugin check: %s: %w", shownOutput(out), err)
	}

	out, err = vmGuard(ctx, p.vm, "plugins-check")
	if errors.Is(err, errVMNotAnswering) {
		return findings, fmt.Errorf("reading vm plugins: %w: %w", err, ErrSkipped)
	}

	if err != nil {
		return findings, fmt.Errorf("reading vm plugins: %w", err)
	}

	vmFindings, err := pluginFindings("vm", out, "In the VM: "+pluginFix(vmDotclaudeDir, "vm"))
	if errors.Is(err, errEmptyReport) {
		return findings, fmt.Errorf("parsing vm plugin check: %w; %s", err, vmRebuildHint)
	}

	if err != nil {
		return findings, fmt.Errorf("parsing vm plugin check: %s: %w", shownOutput(out), err)
	}

	return append(findings, vmFindings...), nil
}

func pluginFindings(side string, out []byte, fix string) ([]Finding, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, errEmptyReport
	}

	var report pluginReport
	if err := json.Unmarshal(out, &report); err != nil {
		return nil, err
	}

	findings := make([]Finding, 0, len(report.Drift)+len(report.Warnings))
	for _, item := range report.Drift {
		findings = append(findings, Finding{Severity: logs.SeverityMedium, Message: item.message(side), Fix: fix})
	}

	for _, item := range report.Warnings {
		findings = append(findings, Finding{Severity: logs.SeverityLow, Message: item.message(side), Fix: fix})
	}

	if len(findings) > maxPluginItems {
		dropped := len(findings) - maxPluginItems
		findings = append(findings[:maxPluginItems], Finding{
			Severity: logs.SeverityMedium,
			Message:  fmt.Sprintf("%s plugin check reported %d more items than shown", side, dropped),
			Fix:      fix,
		})
	}

	return findings, nil
}

func shownOutput(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if len(line) > maxOutputShown {
		line = line[:maxOutputShown]
	}

	return strconv.Quote(line)
}

func pluginFix(dir, scope string) string {
	return fmt.Sprintf(
		"Run python3 %s --allowlist %s --scope %s and bring the plugin in line with plugins.yaml.",
		filepath.Join(dir, "scripts", "check_plugins.py"),
		filepath.Join(dir, "plugins.yaml"),
		scope,
	)
}

func (i pluginItem) message(side string) string {
	return fmt.Sprintf("%s plugin %q: %q (want %q, got %q)", side, i.Name, i.Kind, i.Want, i.Got)
}
