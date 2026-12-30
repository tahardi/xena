package audit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var errBroken = errors.New("broken")

func clock(times []time.Time) func() time.Time {
	return func() time.Time {
		now := times[0]
		times = times[1:]
		return now
	}
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
}

func severities(findings []Finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Severity)
	}
	return out
}

type fakeVM map[string]fakeResult

func (f fakeVM) Run(_ context.Context, verb string, args []string, _ io.Reader) ([]byte, error) {
	key := strings.Join(append([]string{verb}, args...), " ")
	result, ok := f[key]
	if !ok {
		return nil, fmt.Errorf("%w: vm %s", errUnexpectedCommand, key)
	}
	return []byte(result.out), result.err
}
