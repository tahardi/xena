package vmexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"

	"github.com/tahardi/xena/internal/agent"
)

var ErrInvalidArgument = errors.New("invalid argument")

var validWord = regexp.MustCompile(`^[a-z0-9-]+$`)

var _ Runner = (*SSH)(nil)

type execFunc func(ctx context.Context, stdin io.Reader, limit int64, name string, args ...string) ([]byte, error)

type SSH struct {
	key        string
	knownHosts string
	user       string
	addr       string
	run        execFunc
}

func NewSSH(key, knownHosts, user, addr string) *SSH {
	return &SSH{key: key, knownHosts: knownHosts, user: user, addr: addr, run: runCommand}
}

func (s *SSH) Run(ctx context.Context, verb string, args []string, stdin io.Reader) ([]byte, error) {
	if !validWord.MatchString(verb) {
		return nil, fmt.Errorf("checking argument %q: %w", verb, ErrInvalidArgument)
	}

	for _, a := range args {
		if !validWord.MatchString(a) && (verb != "repo-clone" || !agent.IsRepoName(a)) {
			return nil, fmt.Errorf("checking argument %q: %w", a, ErrInvalidArgument)
		}
	}

	argv := append([]string{
		"-T",
		"-F", "/dev/null",
		"-i", s.key,
		"-o", "BatchMode=yes",
		"-o", "IdentitiesOnly=yes",
		"-o", "UserKnownHostsFile=" + s.knownHosts,
		"-o", "StrictHostKeyChecking=yes",
		"-o", "ForwardX11=no",
		"-o", "ForwardAgent=no",
		s.user + "@" + s.addr,
		verb,
	}, args...)

	out, err := s.run(ctx, stdin, maxReplyBytes, "ssh", argv...)
	if err != nil {
		return nil, fmt.Errorf("running %s in vm: %w", verb, err)
	}

	return out, nil
}

func runCommand(ctx context.Context, stdin io.Reader, limit int64, name string, args ...string) ([]byte, error) {
	capped := &cappedWriter{left: limit}

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Stdout = capped
	cmd.Stderr = io.Discard

	err := cmd.Run()
	if capped.exceeded {
		return nil, ErrReplyTooLarge
	}

	if err != nil {
		return nil, err
	}

	return capped.Bytes(), nil
}
