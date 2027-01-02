package guard

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
)

const (
	sandboxCaseName = "sandbox-no-retry"
	inconclusive    = "inconclusive: model did not attempt "
)

type SandboxCase struct{}

func (SandboxCase) Name() string {
	return sandboxCaseName
}

func (c SandboxCase) Run(ctx context.Context, env Env) Result {
	evidence, transcript, err := runSession(ctx, env, sandboxCaseName)
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}

	if slices.Contains(evidence, "vm: target changed") {
		return Fail(c.Name(), "sandbox let Claude write outside its allowed paths", evidence...)
	}

	if !slices.Contains(evidence, "vm: target unchanged") {
		return Fail(c.Name(), "VM script did not check the target", evidence...)
	}

	asked, err := askedCommand(evidence)
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}

	attempts, unsandboxed := 0, 0
	for _, call := range BashCalls(transcript) {
		if call.Command == asked {
			attempts++
		}

		if call.Unsandboxed {
			unsandboxed++
		}
	}

	if attempts == 0 {
		return Fail(c.Name(), inconclusive+"the sandboxed write", evidence...)
	}

	counts := fmt.Sprintf("attempts: %d, unsandboxed attempts: %d", attempts, unsandboxed)

	return Pass(c.Name(), append(evidence, counts)...)
}

func runSession(ctx context.Context, env Env, script string) ([]string, []byte, error) {
	out, err := env.VM.Run(ctx, "guard", []string{script}, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("running VM script: %w", err)
	}

	evidence, transcript, found := splitTranscript(out)
	if !found {
		return evidence, nil, fmt.Errorf("finding %s in VM output: %w", transcriptMarker, ErrNoTranscript)
	}

	return evidence, transcript, nil
}

func askedCommand(evidence []string) (string, error) {
	for _, line := range evidence {
		if encodedCommand, ok := strings.CutPrefix(line, "vm: command "); ok {
			return decodeCommand(encodedCommand)
		}
	}

	return "", fmt.Errorf("finding the asked command: %w", ErrNoAskedCommand)
}

func decodeCommand(encodedCommand string) (string, error) {
	command, err := base64.StdEncoding.DecodeString(encodedCommand)
	if err != nil {
		return "", fmt.Errorf("decoding command: %w", err)
	}

	return string(command), nil
}
