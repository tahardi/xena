package vm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const dotclaudeResolveTimeout = 30 * time.Second

var errNotCommit = errors.New("want a 40-character commit")

func (m *Machine) resolveDotclaude(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, dotclaudeResolveTimeout)
	defer cancel()

	out, err := m.run(ctx, nil, "git", "ls-remote", dotclaudeURL, "refs/heads/main")
	if err != nil {
		return fmt.Errorf("resolving dotclaude main: %w", err)
	}

	sha := ""
	if fields := strings.Fields(string(out)); len(fields) > 0 {
		sha = fields[0]
	}

	if !refPattern.MatchString(sha) {
		return fmt.Errorf("resolving dotclaude main: got %q, %w", sha, errNotCommit)
	}

	m.config.DotclaudeRef = sha

	return nil
}
