package vmexec

import (
	"errors"
	"io"
)

const (
	unpackCapBytes     = 1 << 30
	replyHeadroomBytes = 64 << 20
	maxReplyBytes      = unpackCapBytes + replyHeadroomBytes
)

var ErrReplyTooLarge = errors.New("vm reply too large")

type cappedWriter struct {
	w        io.Writer
	left     int64
	exceeded bool
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		c.exceeded = true
		return 0, ErrReplyTooLarge
	}

	n, err := c.w.Write(p)
	c.left -= int64(n)

	return n, err
}
