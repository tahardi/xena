package apparmortest

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var permsPattern = regexp.MustCompile(`^[rwaklmixuUpPcCD]+$`)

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
		fields := strings.Fields(stripQualifiers(line))
		isPath := len(fields) > 0 && isPathField(fields[0])
		isPermsFirst := len(fields) > 1 && permsPattern.MatchString(fields[0]) && isPathField(fields[1])
		if (isPath || isPermsFirst) && strings.HasSuffix(line, ",") {
			rules = append(rules, line)
		}
	}

	return rules
}

func RulePerms(rule string) string {
	fields := strings.Fields(strings.TrimSuffix(stripQualifiers(rule), ","))
	if isPathField(fields[0]) {
		return fields[1]
	}

	return fields[0]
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

func stripQualifiers(line string) string {
	for _, qualifier := range []string{"audit ", "allow ", "owner "} {
		line = strings.TrimPrefix(line, qualifier)
	}

	return line
}

func isPathField(field string) bool {
	return strings.HasPrefix(field, "/") || strings.HasPrefix(field, "@{")
}
