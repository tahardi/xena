package vm

import (
	"bytes"
	"log/slog"
	"strings"
	"sync/atomic"
)

type consoleLog struct {
	logger  *slog.Logger
	pending []byte
	stopped atomic.Bool
}

func newConsoleLog(logger *slog.Logger) *consoleLog {
	return &consoleLog{logger: logger}
}

func (c *consoleLog) Write(p []byte) (int, error) {
	if c.stopped.Load() {
		return len(p), nil
	}

	c.pending = append(c.pending, p...)

	for {
		end := bytes.IndexByte(c.pending, '\n')
		next := end + 1

		if end < 0 && len(c.pending) >= followSize {
			end, next = followSize, followSize
		}

		if end < 0 {
			return len(p), nil
		}

		c.log(string(c.pending[:end]))

		c.pending = c.pending[next:]
	}
}

func (c *consoleLog) log(line string) {
	line = plainText(strings.TrimRight(line, "\r"))
	if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "[") {
		return
	}

	c.logger.Info("vm console", "line", line)
}

func (c *consoleLog) stop() {
	if c != nil {
		c.stopped.Store(true)
	}
}
