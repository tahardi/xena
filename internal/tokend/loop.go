package tokend

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/vmexec"
)

const (
	refreshLead  = 10 * time.Minute
	minWait      = 30 * time.Second
	unlockRetry  = 5 * time.Minute
	quickRetry   = 10 * time.Second
	quickTries   = 3
	slowTries    = 3
	lockedWait   = 6 * time.Hour
	refreshRetry = time.Minute
)

type Minter interface {
	InstallationToken(ctx context.Context) (github.Token, error)
}

type Loop struct {
	Unlock func(ctx context.Context) (Minter, error)
	Locked func(ctx context.Context)
	Runner vmexec.Runner
	Now    func() time.Time
	Logger *slog.Logger
	Wake   <-chan struct{}
	minter Minter
	until  time.Time
	failed int
}

func (l *Loop) Step(ctx context.Context) (time.Duration, error) {
	now := l.Now()

	if l.minter == nil || !now.Before(l.until) {
		l.minter = nil

		minter, err := l.Unlock(ctx)
		if err != nil {
			l.failed++

			return l.unlockWait(ctx), fmt.Errorf("unlocking app key: %w", err)
		}

		l.failed = 0
		l.minter = minter
		y, m, d := now.Date()
		l.until = time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
	}

	tok, err := l.minter.InstallationToken(ctx)
	if err != nil {
		return refreshRetry, fmt.Errorf("minting token: %w", err)
	}

	if _, err := l.Runner.Run(ctx, "token-put", nil, strings.NewReader(tok.Value)); err != nil {
		return refreshRetry, fmt.Errorf("pushing token: %w", err)
	}

	l.Logger.Info("pushed token", "expires_at", tok.ExpiresAt)

	return max(tok.ExpiresAt.Sub(now)-refreshLead, minWait), nil
}

func (l *Loop) Run(ctx context.Context) error {
	for {
		wait, err := l.Step(ctx)
		if err != nil {
			l.Logger.Error("refreshing token", "error", err)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		case <-l.Wake:
			l.Logger.Info("woken to push a token now")
		}
	}
}

func (l *Loop) unlockWait(ctx context.Context) time.Duration {
	if l.failed <= quickTries {
		return quickRetry
	}

	if l.failed <= quickTries+slowTries {
		return unlockRetry
	}

	if l.failed != quickTries+slowTries+1 {
		return lockedWait
	}

	l.Logger.Warn("stopping unlock prompts", "retry_in", lockedWait.String())

	if l.Locked != nil {
		l.Locked(ctx)
	}

	return lockedWait
}
