package audit

import (
	"context"
	"fmt"
	"strings"

	"github.com/tahardi/xena/internal/logs"
)

const (
	nftPath       = "/usr/sbin/nft"
	vmFirewallFix = "Run sudo systemctl restart xena-nftables.service. If xena-tokend is running, " +
		"also run systemctl start xena-tokend-fence@$(id -u).service. Then run xena audit again."
)

type VMFirewall struct {
	cmd Commander
}

func NewVMFirewall(cmd Commander) *VMFirewall {
	return &VMFirewall{cmd: cmd}
}

func (*VMFirewall) Name() string {
	return "desktop-vm-firewall"
}

func (v *VMFirewall) Run(ctx context.Context) ([]Finding, error) {
	var findings []Finding

	out, err := v.cmd.Output(ctx, nftPath, "list", "table", "inet", "xena")
	if err != nil && !unreadableRuleset(string(out)) {
		findings = append(findings, vmFirewallFinding("vm firewall table is not loaded"))
	}

	state, _ := v.cmd.Output(ctx, "systemctl", "is-active", "xena-nftables.service")
	unit := strings.TrimSpace(string(state))
	if unit == "" {
		unit = "unknown"
	}

	if unit != "active" {
		findings = append(findings, vmFirewallFinding(fmt.Sprintf("xena-nftables service is %q, not active", unit)))
	}
	return findings, nil
}

func unreadableRuleset(out string) bool {
	return strings.Contains(out, "not permitted") || strings.Contains(out, "Permission denied")
}

func vmFirewallFinding(message string) Finding {
	return Finding{Severity: logs.SeverityHigh, Message: message, Fix: vmFirewallFix}
}
