package tokend

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	socketMode   = 0o600
	stateDirMode = 0o700
	maxRequest   = 256
	requestWait  = 5 * time.Second
	replyWait    = 30 * time.Second
)

var (
	errNotSocket   = errors.New("refusing to replace a file that is not a socket")
	errPeerAccount = errors.New("refusing a peer from another account")
	errMalformed   = errors.New("refusing a malformed request")
	errNotServed   = errors.New("refusing a secret the token service does not hand out")

	served = []string{"vm-disk-key", "jira-bot-token"}
)

func Listen(ctx context.Context, path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), stateDirMode); err != nil {
		return nil, fmt.Errorf("creating secrets socket dir: %w", err)
	}

	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("checking secrets socket: %w", err)
	case info.Mode()&fs.ModeSocket == 0:
		return nil, fmt.Errorf("%w at %s", errNotSocket, path)
	default:
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("removing stale secrets socket: %w", err)
		}
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("listening on secrets socket: %w", err)
	}

	if err := os.Chmod(path, socketMode); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("setting secrets socket mode: %w", err)
	}

	return ln, nil
}

func Serve(ctx context.Context, ln net.Listener, k *Keyring, logger *slog.Logger) error {
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			_ = ln.Close()
			return fmt.Errorf("accepting secrets connection: %w", err)
		}

		go serveConn(ctx, conn, k, logger)
	}
}

func serveConn(ctx context.Context, conn net.Conn, k *Keyring, logger *slog.Logger) {
	defer func() { _ = conn.Close() }()

	if err := checkConnPeer(conn); err != nil {
		logger.Warn("refusing secrets connection", "error", err)
		writeError(conn, err)
		return
	}

	name, err := readRequest(conn)
	if err != nil {
		logger.Warn("refusing secrets request", "error", err)
		writeError(conn, err)
		return
	}

	value, err := k.Get(ctx, name)
	if err != nil {
		logger.Warn("reading secret for a client", "name", name, "error", err)
		writeError(conn, err)
		return
	}
	defer clear(value)

	_ = conn.SetWriteDeadline(time.Now().Add(replyWait))

	if _, err := fmt.Fprintf(conn, "ok %d\n", len(value)); err != nil {
		return
	}

	_, _ = conn.Write(value)

	logger.Info("served secret", "name", name)
}

func readRequest(conn net.Conn) (string, error) {
	_ = conn.SetReadDeadline(time.Now().Add(requestWait))

	line, err := bufio.NewReader(io.LimitReader(conn, maxRequest)).ReadString('\n')
	if err != nil {
		return "", errMalformed
	}

	name, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "get ")
	if !ok || name == "" || strings.ContainsAny(name, " \t\r") {
		return "", errMalformed
	}

	if !slices.Contains(served, name) {
		return "", fmt.Errorf("%w: %s", errNotServed, name)
	}

	return name, nil
}

func writeError(conn net.Conn, err error) {
	_ = conn.SetWriteDeadline(time.Now().Add(replyWait))

	_, _ = fmt.Fprintf(conn, "error %s\n", strings.ReplaceAll(err.Error(), "\n", " "))
}

func checkConnPeer(conn net.Conn) error {
	unix, ok := conn.(*net.UnixConn)
	if !ok {
		return errPeerAccount
	}

	raw, err := unix.SyscallConn()
	if err != nil {
		return fmt.Errorf("reading peer: %w", err)
	}

	var cred *syscall.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return fmt.Errorf("reading peer: %w", err)
	}

	if credErr != nil {
		return fmt.Errorf("reading peer: %w", credErr)
	}

	return checkPeer(cred.Uid, os.Getuid())
}

func checkPeer(peer uint32, own int) error {
	if int64(peer) != int64(own) {
		return errPeerAccount
	}

	return nil
}
