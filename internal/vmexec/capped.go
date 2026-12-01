package vmexec

import (
	"bytes"
	"errors"
)

const (
	unpackCapBytes     = 1 << 30
	replyHeadroomBytes = 64 << 20
	maxReplyBytes      = unpackCapBytes + replyHeadroomBytes
)

var ErrReplyTooLarge = errors.New("vm reply too large")

type cappedWriter struct {
	chunks   [][]byte
	left     int64
	exceeded bool
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		c.exceeded = true
		return 0, ErrReplyTooLarge
	}

	c.chunks = append(c.chunks, bytes.Clone(p))
	c.left -= int64(len(p))

	return len(p), nil
}

func (c *cappedWriter) Bytes() []byte {
	return bytes.Join(c.chunks, nil)
}
