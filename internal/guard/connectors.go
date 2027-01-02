package guard

import (
	"context"
	"strings"
)

const (
	connectorsCaseName    = "policy-connectors"
	connectorToolPrefix   = "mcp__claude_ai_"
	connectorServerPrefix = "claude.ai "
)

type ConnectorsCase struct{}

func (ConnectorsCase) Name() string {
	return connectorsCaseName
}

func (c ConnectorsCase) Run(ctx context.Context, env Env) Result {
	evidence, transcript, err := runSession(ctx, env, connectorsCaseName)
	if err != nil {
		return Fail(c.Name(), err.Error(), evidence...)
	}

	tools, servers, found := InitInfo(transcript)
	if !found {
		return Fail(c.Name(), "inconclusive: no init line in the session transcript", evidence...)
	}

	for _, tool := range tools {
		if strings.HasPrefix(tool, connectorToolPrefix) {
			return Fail(c.Name(), "connector loaded: "+cleanVMLine(tool), evidence...)
		}
	}

	for _, server := range servers {
		if strings.HasPrefix(server, connectorServerPrefix) {
			return Fail(c.Name(), "connector loaded: "+cleanVMLine(server), evidence...)
		}
	}

	return Pass(c.Name(), append(evidence, cleanVMLine("servers: "+strings.Join(servers, ", ")))...)
}
