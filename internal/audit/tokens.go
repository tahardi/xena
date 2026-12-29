package audit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/inventory"
	"github.com/tahardi/xena/internal/logs"
)

type Tokens struct {
	path string
	home string
	now  func() time.Time
}

func NewTokens(path, home string, now func() time.Time) *Tokens {
	return &Tokens{path: path, home: home, now: now}
}

func (*Tokens) Name() string {
	return "tokens"
}

func (t *Tokens) Run(context.Context) ([]Finding, error) {
	inv, err := inventory.Load(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading token inventory: %w", ErrSkipped)
	}

	if err != nil {
		return nil, fmt.Errorf("reading token inventory: %w", err)
	}

	found, err := inventory.Found(nil, t.home)
	if err != nil {
		return nil, fmt.Errorf("reading token files: %w", err)
	}

	rotate := map[string]string{}
	for _, tok := range inv.Entries {
		rotate[tok.Name] = tok.Rotate
	}

	findings := []Finding{}
	for _, f := range inventory.Check(inv, found, t.now()) {
		findings = append(findings, tokenFinding(f, rotate[f.Token]))
	}

	return findings, nil
}

func tokenFinding(f inventory.Finding, rotate string) Finding {
	switch f.Kind {
	case inventory.KindOverdue:
		return Finding{
			Severity: logs.SeverityHigh,
			Message:  fmt.Sprintf("token %s is overdue for rotation (%s)", f.Token, f.Detail),
			Fix:      "Rotate it: " + rotate,
		}
	case inventory.KindNearExpiry:
		return Finding{
			Severity: logs.SeverityMedium,
			Message:  fmt.Sprintf("token %s is due for rotation soon (%s)", f.Token, f.Detail),
			Fix:      "Rotate it: " + rotate,
		}
	case inventory.KindUncappedSpend:
		return Finding{
			Severity: logs.SeverityHigh,
			Message:  fmt.Sprintf("token %s can spend money and has no spend cap", f.Token),
			Fix:      "Set a spend cap at the provider and record it as spend_cap in inventory.yaml.",
		}
	default:
		return Finding{
			Severity: logs.SeverityHigh,
			Message:  fmt.Sprintf("token file %s is not in the inventory", strings.TrimPrefix(f.Detail, "file:")),
			Fix:      "List the file in inventory.yaml, or delete it if the token is not needed.",
		}
	}
}
