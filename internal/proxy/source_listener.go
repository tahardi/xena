package proxy

import (
	"log/slog"
	"net"
	"net/netip"
	"sync"

	"github.com/tahardi/xena/internal/logs"
)

const maxConns = 64

type sourceListener struct {
	net.Listener

	source netip.Addr
	logger *slog.Logger
	slots  chan struct{}
}

func (l *sourceListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		if !l.allowed(conn) {
			l.logger.Warn("refusing connection", "remote", conn.RemoteAddr().String())
			_ = conn.Close()
			continue
		}

		select {
		case l.slots <- struct{}{}:
		default:
			l.logger.Warn(
				"refusing connection over the cap",
				"remote", conn.RemoteAddr().String(),
				"decision", logs.DecisionRefuseConns,
			)
			_ = conn.Close()
			continue
		}

		return &slotConn{Conn: conn, slots: l.slots}, nil
	}
}

func (l *sourceListener) allowed(conn net.Conn) bool {
	if conn.RemoteAddr().Network() == "unix" && !l.source.IsValid() {
		return true
	}

	remote, err := netip.ParseAddrPort(conn.RemoteAddr().String())
	return err == nil && remote.Addr().Unmap() == l.source
}

type slotConn struct {
	net.Conn

	slots chan struct{}
	once  sync.Once
}

func (c *slotConn) Close() error {
	defer c.once.Do(func() { <-c.slots })
	return c.Conn.Close()
}

func (c *slotConn) CloseWrite() error {
	closeWrite(c.Conn)
	return nil
}
