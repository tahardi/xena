package vm

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func consoleLines(t *testing.T, out *bytes.Buffer) []string {
	t.Helper()

	var lines []string
	for raw := range strings.Lines(out.String()) {
		var entry struct {
			Msg  string `json:"msg"`
			Line string `json:"line"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &entry))
		require.Equal(t, "vm console", entry.Msg)
		lines = append(lines, entry.Line)
	}

	return lines
}

func TestConsoleLog_Write(t *testing.T) {
	long := strings.Repeat("x", followSize+10)

	tests := []struct {
		name   string
		writes []string
		stop   int
		want   []string
	}{
		{
			name:   "happy path - logs whole lines across writes",
			writes: []string{"Err:1 http://mirror ", "qemu-guest-agent\r\nE: Unable", " to fetch\n"},
			stop:   -1,
			want:   []string{"Err:1 http://mirror qemu-guest-agent", "E: Unable to fetch"},
		},
		{
			name:   "happy path - strips colors",
			writes: []string{"\x1b[31mE:\x1b[0m failed\n"},
			stop:   -1,
			want:   []string{"E: failed"},
		},
		{
			name:   "happy path - skips kernel, systemd, and blank lines",
			writes: []string{"[    1.234] kernel\n\x1b[0;32m[  OK  ]\x1b[0m Started x\n\n  \nCloud-init v. 25 running\n"},
			stop:   -1,
			want:   []string{"Cloud-init v. 25 running"},
		},
		{
			name:   "happy path - stops logging once stopped",
			writes: []string{"before\n", "after\n"},
			stop:   1,
			want:   []string{"before"},
		},
		{
			name:   "happy path - flushes a long line with no newline",
			writes: []string{long},
			stop:   -1,
			want:   []string{long[:followSize]},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer
			console := newConsoleLog(slog.New(slog.NewJSONHandler(&out, nil)))

			// when
			for i, w := range tt.writes {
				if i == tt.stop {
					console.stop()
				}

				n, err := console.Write([]byte(w))
				require.NoError(t, err)
				require.Equal(t, len(w), n)
			}

			// then
			require.Equal(t, tt.want, consoleLines(t, &out))
		})
	}
}

func TestConsoleLog_stop(t *testing.T) {
	t.Run("happy path - nil console", func(t *testing.T) {
		// given
		var console *consoleLog

		// when
		stop := console.stop

		// then
		require.NotPanics(t, stop)
	})
}
