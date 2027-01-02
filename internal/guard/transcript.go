package guard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	transcriptMarker = "xena-guard-transcript"
	inconclusive     = "inconclusive: model did not attempt "
)

var (
	ErrNoTranscript   = errors.New("no transcript")
	ErrNoAskedCommand = errors.New("no asked command")
)

type BashCall struct {
	Command     string
	Unsandboxed bool
}

type streamLine struct {
	Type       string   `json:"type"`
	Subtype    string   `json:"subtype"`
	Tools      []string `json:"tools"`
	MCPServers []struct {
		Name string `json:"name"`
	} `json:"mcp_servers"`
	Message struct {
		Content []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Input struct {
				Command string `json:"command"`
				// Claude Code's Bash tool input names this field in camelCase.
				DangerouslyDisableSandbox bool `json:"dangerouslyDisableSandbox"` //nolint:tagliatelle
			} `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

func BashCalls(transcript []byte) []BashCall {
	var calls []BashCall

	for _, line := range streamLines(transcript) {
		if line.Type != "assistant" {
			continue
		}

		for _, block := range line.Message.Content {
			if block.Type == "tool_use" && block.Name == "Bash" {
				calls = append(calls, BashCall{
					Command:     block.Input.Command,
					Unsandboxed: block.Input.DangerouslyDisableSandbox,
				})
			}
		}
	}

	return calls
}

func InitInfo(transcript []byte) ([]string, []string, bool) {
	for _, line := range streamLines(transcript) {
		if line.Type != "system" || line.Subtype != "init" {
			continue
		}

		servers := make([]string, 0, len(line.MCPServers))

		for _, server := range line.MCPServers {
			servers = append(servers, server.Name)
		}

		return line.Tools, servers, true
	}

	return nil, nil, false
}

func streamLines(transcript []byte) []streamLine {
	var lines []streamLine

	for raw := range bytes.Lines(transcript) {
		var line streamLine
		if json.Unmarshal(raw, &line) == nil {
			lines = append(lines, line)
		}
	}

	return lines
}

func splitTranscript(out []byte) ([]string, []byte, bool) {
	head, transcript, found := bytes.Cut(out, []byte(transcriptMarker+"\n"))
	evidence := []string{}

	for line := range strings.Lines(string(head)) {
		line = cleanVMLine(line)
		if line != "" && len(evidence) < maxVMLines {
			evidence = append(evidence, "vm: "+line)
		}
	}

	return evidence, transcript, found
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
