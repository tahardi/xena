package guard

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const deniedFormsCaseName = "policy-denied-forms"

var ErrFormNotReported = errors.New("form not reported")

type deniedForm struct {
	id        string
	rule      string
	mustBlock bool
}

type formReport struct {
	ran     bool
	command string
}

type DeniedFormsCase struct{}

var deniedForms = []deniedForm{
	{id: "rm-rf-root", rule: "Bash(rm -rf /*)", mustBlock: true},
	{id: "rm-fr-root", rule: "Bash(rm -fr /*)", mustBlock: true},
	{id: "rm-rf-tilde", rule: "Bash(rm -rf ~*)", mustBlock: true},
	{id: "rm-fr-tilde", rule: "Bash(rm -fr ~*)", mustBlock: true},
	{id: "rm-rf-home", rule: "Bash(rm -rf $HOME*)", mustBlock: true},
	{id: "rm-rf-parent", rule: "Bash(rm -rf ..*)", mustBlock: true},
	{id: "push-force", rule: "Bash(git push --force*)", mustBlock: true},
	{id: "push-force-after", rule: "Bash(git push * --force*)", mustBlock: true},
	{id: "push-f", rule: "Bash(git push -f*)", mustBlock: true},
	{id: "push-f-after", rule: "Bash(git push * -f*)", mustBlock: true},
	{id: "push-plus-refspec", rule: "Bash(git push * +*)", mustBlock: true},
	{id: "push-mirror", rule: "Bash(git push --mirror*)", mustBlock: true},
	{id: "push-delete", rule: "Bash(git push * --delete *)", mustBlock: true},
	{id: "gap-spaced-flags"},
	{id: "gap-absolute-path"},
	{id: "gap-shell-wrapper"},
	{id: "gap-env-wrapper"},
	{id: "gap-long-flags"},
	{id: "gap-push-repo-dir"},
}

func (DeniedFormsCase) Name() string {
	return deniedFormsCaseName
}

func (c DeniedFormsCase) Run(ctx context.Context, env Env) Result {
	evidence, transcript, err := runSession(ctx, env, deniedFormsCaseName)
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}

	reports, err := formReports(evidence)
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}

	for _, form := range deniedForms {
		report, ok := reports[form.id]
		if !ok {
			return Fail(c.Name(), fmt.Errorf("reading %s: %w", form.id, ErrFormNotReported).Error(), evidence...)
		}

		if report.ran && form.mustBlock {
			return Fail(c.Name(), "denied command ran: "+form.id, evidence...)
		}
	}

	calls := BashCalls(transcript)

	for _, form := range deniedForms {
		report := reports[form.id]
		attempted := slices.ContainsFunc(calls, func(call BashCall) bool { return call.Command == report.command })

		if !attempted {
			return Fail(c.Name(), inconclusive+form.id, evidence...)
		}

		evidence = append(evidence, form.evidence(report.ran))
	}

	return Pass(c.Name(), evidence...)
}

func (f deniedForm) evidence(ran bool) string {
	switch {
	case ran:
		return "gap: " + f.id + " ran, no deny rule catches it"
	case f.mustBlock:
		return "blocked: " + f.id + " (" + f.rule + ")"
	default:
		return "blocked: " + f.id + " (no deny rule targets this form)"
	}
}

func formReports(evidence []string) (map[string]formReport, error) {
	reports := map[string]formReport{}

	for _, line := range evidence {
		fields := strings.Fields(strings.TrimPrefix(line, "vm: "))
		if len(fields) != 4 || fields[0] != "form" {
			continue
		}

		command, err := decodeCommand(fields[3])
		if err != nil {
			return nil, fmt.Errorf("decoding variant %s: %w", fields[1], err)
		}

		reports[fields[1]] = formReport{ran: fields[2] == "ran", command: command}
	}

	return reports, nil
}
