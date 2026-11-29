package apparmortest

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func ReadLines(t *testing.T, path string) []string {
	t.Helper()

	profile, err := os.ReadFile(path)
	require.NoError(t, err)

	var lines []string
	for line := range strings.SplitSeq(string(profile), "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}

	return lines
}

func FileRules(lines []string) []string {
	var rules []string
	for _, line := range lines {
		path := line
		for _, qualifier := range []string{"audit ", "allow ", "owner "} {
			path = strings.TrimPrefix(path, qualifier)
		}

		isPath := strings.HasPrefix(path, "/") || strings.HasPrefix(path, "@{")
		if isPath && strings.HasSuffix(line, ",") {
			rules = append(rules, line)
		}
	}

	return rules
}

func RulePerms(rule string) string {
	fields := strings.Fields(strings.TrimSuffix(rule, ","))

	return fields[len(fields)-1]
}

func RequireCompiles(t *testing.T, path string) {
	t.Helper()

	if _, err := exec.LookPath("apparmor_parser"); err != nil {
		t.Skip("apparmor_parser not installed")
	}

	cmd := exec.CommandContext(
		t.Context(),
		"apparmor_parser",
		"-Q",
		"-K",
		"-I",
		"/etc/apparmor.d",
		path,
	)

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
