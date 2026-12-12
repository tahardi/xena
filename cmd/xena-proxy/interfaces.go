package main

import (
	"log/slog"
	"net"
)

func loggedAddrs(read func() ([]net.Addr, error), logger *slog.Logger) func() ([]net.Addr, error) {
	return func() ([]net.Addr, error) {
		addrs, err := read()
		if err != nil {
			logger.Warn("reading interface addresses", "error", err)
		}

		return addrs, err
	}
}
