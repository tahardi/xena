package proxy

import (
	"log/slog"
	"net"
	"net/netip"
	"slices"
)

type sourceListener struct {
	net.Listener

	sources []netip.Addr
	logger  *slog.Logger
}

func (l *sourceListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		if conn.RemoteAddr().Network() == "unix" && len(l.sources) == 0 {
			return conn, nil
		}

		remote, err := netip.ParseAddrPort(conn.RemoteAddr().String())
		if err == nil && slices.Contains(l.sources, remote.Addr().Unmap()) {
			return conn, nil
		}

		l.logger.Warn("refusing connection", "remote", conn.RemoteAddr().String())
		_ = conn.Close()
	}
}
