package secrets

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	agentPromptDelay = 500 * time.Millisecond
	maxSecretSize    = 1 << 20
)

var errAgentReply = errors.New("reading token service reply")

type Fallback interface {
	Get(ctx context.Context, name string) ([]byte, error)
	Put(name string, value io.Reader) error
}

type Agent struct {
	socket   string
	fallback Fallback
	prompt   io.Writer
}

func NewAgent(socket string, fallback Fallback, prompt io.Writer) *Agent {
	return &Agent{socket: socket, fallback: fallback, prompt: prompt}
}

func (a *Agent) Get(ctx context.Context, name string) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}

	value, err := a.fromSocket(ctx, name)
	if err == nil {
		return value, nil
	}

	return a.fallback.Get(ctx, name)
}

func (a *Agent) Put(name string, value io.Reader) error {
	return a.fallback.Put(name, value)
}

func (a *Agent) fromSocket(ctx context.Context, name string) ([]byte, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", a.socket)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	if _, err := fmt.Fprintf(conn, "get %s\n", name); err != nil {
		return nil, err
	}

	reader := bufio.NewReader(conn)

	header, err := a.readHeader(conn, reader, name)
	if err != nil {
		return nil, err
	}

	size, err := parseHeader(header)
	if err != nil {
		return nil, err
	}

	value := make([]byte, size)
	if _, err := io.ReadFull(reader, value); err != nil {
		clear(value)
		return nil, fmt.Errorf("%w: %w", errAgentReply, err)
	}

	return value, nil
}

func (a *Agent) readHeader(conn net.Conn, reader *bufio.Reader, name string) (string, error) {
	_ = conn.SetReadDeadline(time.Now().Add(agentPromptDelay))

	header, err := reader.ReadString('\n')
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return header, err
	}

	_, _ = fmt.Fprintf(a.prompt, "waiting for the token service to unlock %s, touch your YubiKey\n", name)

	_ = conn.SetReadDeadline(time.Time{})

	rest, err := reader.ReadString('\n')

	return header + rest, err
}

func parseHeader(header string) (int, error) {
	field, ok := strings.CutPrefix(strings.TrimSuffix(header, "\n"), "ok ")
	if !ok {
		return 0, fmt.Errorf("%w: %s", errAgentReply, strings.TrimSpace(header))
	}

	size, err := strconv.Atoi(field)
	if err != nil || size < 0 || size > maxSecretSize {
		return 0, fmt.Errorf("%w: bad length %q", errAgentReply, field)
	}

	return size, nil
}
