package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vmexec"
)

const vmDotclaudeDir = "/usr/local/share/dotclaude"

var errVMNotAnswering = errors.New("vm not answering")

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
		return nil, fmt.Errorf("parsing desktop plugin check: %w", err)
	}

	out, err = vmGuard(ctx, p.vm, "plugins-check")
	if errors.Is(err, errVMNotAnswering) {
		return findings, fmt.Errorf("reading vm plugins: %w: %w", err, ErrSkipped)
	}

	if err != nil {
		return findings, fmt.Errorf("reading vm plugins: %w", err)
	}

	vmFindings, err := pluginFindings("vm", out, "In the VM: "+pluginFix(vmDotclaudeDir, "vm"))
	if err != nil {
		return findings, fmt.Errorf("parsing vm plugin check: %w", err)
	}

	return append(findings, vmFindings...), nil
}

func pluginFindings(side string, out []byte, fix string) ([]Finding, error) {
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

	return findings, nil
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
	return fmt.Sprintf("%s plugin %s: %s (want %q, got %q)", side, i.Name, i.Kind, i.Want, i.Got)
}

func vmGuard(ctx context.Context, vm vmexec.Runner, script string) ([]byte, error) {
	if vm == nil {
		return nil, fmt.Errorf("no vm address configured: %w", errVMNotAnswering)
	}

	if _, err := vm.Run(ctx, "health", nil, nil); err != nil {
		return nil, fmt.Errorf("%w: %w", errVMNotAnswering, err)
	}

	return vm.Run(ctx, "guard", []string{script}, nil)
}
