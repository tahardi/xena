package tokend_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/github"
	"github.com/tahardi/xena/internal/tokend"
)

var (
	errUnlock = errors.New("made-up unlock failure")
	errMint   = errors.New("made-up mint failure")
	errPush   = errors.New("made-up push failure")
)

type fakeMinter struct {
	token github.Token
	err   error
	calls int
}

func (f *fakeMinter) InstallationToken(_ context.Context) (github.Token, error) {
	f.calls++
	return f.token, f.err
}

type runnerCall struct {
	verb  string
	args  []string
	stdin string
}

type fakeRunner struct {
	err    error
	calls  []runnerCall
	onCall func()
}

func (f *fakeRunner) Run(_ context.Context, verb string, args []string, stdin io.Reader) ([]byte, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return nil, err
	}

	f.calls = append(f.calls, runnerCall{verb: verb, args: args, stdin: string(data)})

	if f.onCall != nil {
		f.onCall()
	}

	return nil, f.err
}

type loopStep struct {
	at            time.Time
	expiresAt     time.Time
	unlockErr     error
	mintErr       error
	pushErr       error
	wantWait      time.Duration
	wantErrPrefix string
}

func TestLoop_Step(t *testing.T) {
	loc := time.FixedZone("test", -5*60*60)
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 10, day, hour, minute, 0, 0, loc)
	}

	failAt := func(at time.Time, wait time.Duration) loopStep {
		return loopStep{at: at, unlockErr: errUnlock, wantWait: wait, wantErrPrefix: "unlocking app key"}
	}

	giveUp := func(at time.Time) []loopStep {
		return []loopStep{
			failAt(at, 10*time.Second),
			failAt(at, 10*time.Second),
			failAt(at, 10*time.Second),
			failAt(at, 5*time.Minute),
			failAt(at, 5*time.Minute),
			failAt(at, 5*time.Minute),
			failAt(at, 6*time.Hour),
		}
	}

	tests := []struct {
		name        string
		steps       []loopStep
		wantUnlocks int
		wantMints   int
		wantPushes  int
		wantLocked  int
		noLocked    bool
	}{
		{
			name: "happy path - first step unlocks, mints, pushes",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 13, 0), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 1,
			wantMints:   1,
			wantPushes:  1,
		},
		{
			name: "happy path - same day reuses key",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 13, 0), wantWait: 50 * time.Minute},
				{at: at(24, 12, 50), expiresAt: at(24, 13, 50), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 1,
			wantMints:   2,
			wantPushes:  2,
		},
		{
			name: "happy path - after local midnight unlocks again",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 13, 0), wantWait: 50 * time.Minute},
				{at: at(25, 0, 5), expiresAt: at(25, 1, 5), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 2,
			wantMints:   2,
			wantPushes:  2,
		},
		{
			name: "happy path - token near expiry waits at least 30s",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 12, 5), wantWait: 30 * time.Second},
			},
			wantUnlocks: 1,
			wantMints:   1,
			wantPushes:  1,
		},
		{
			name: "happy path - midnight is the cutoff",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 13, 0), wantWait: 50 * time.Minute},
				{at: at(24, 23, 59), expiresAt: at(25, 0, 59), wantWait: 50 * time.Minute},
				{at: at(25, 0, 0), expiresAt: at(25, 1, 0), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 2,
			wantMints:   3,
			wantPushes:  3,
		},
		{
			name: "happy path - unlock failure then success pushes",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{at: at(24, 12, 5), expiresAt: at(24, 13, 5), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 2,
			wantMints:   1,
			wantPushes:  1,
		},
		{
			name: "happy path - unlock failures retry quickly three times",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(24, 12, 1),
					unlockErr:     errUnlock,
					wantWait:      5 * time.Minute,
					wantErrPrefix: "unlocking app key",
				},
			},
			wantUnlocks: 4,
			wantMints:   0,
			wantPushes:  0,
		},
		{
			name: "happy path - unlock success resets quick retries",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{at: at(24, 12, 1), expiresAt: at(24, 13, 1), wantWait: 50 * time.Minute},
				{
					at:            at(25, 0, 5),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
			},
			wantUnlocks: 5,
			wantMints:   1,
			wantPushes:  1,
		},
		{
			name: "happy path - push retry mints a fresh token",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					expiresAt:     at(24, 13, 0),
					pushErr:       errPush,
					wantWait:      time.Minute,
					wantErrPrefix: "pushing token",
				},
				{at: at(24, 12, 1), expiresAt: at(24, 13, 1), wantWait: 50 * time.Minute},
			},
			wantUnlocks: 1,
			wantMints:   2,
			wantPushes:  2,
		},
		{
			name: "error - unlock fails after midnight drops old key",
			steps: []loopStep{
				{at: at(24, 12, 0), expiresAt: at(24, 13, 0), wantWait: 50 * time.Minute},
				{
					at:            at(25, 0, 5),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
				{
					at:            at(25, 0, 10),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
			},
			wantUnlocks: 3,
			wantMints:   1,
			wantPushes:  1,
		},
		{
			name:        "happy path - stops asking after three slow retries",
			steps:       giveUp(at(24, 0, 5)),
			wantUnlocks: 7,
			wantLocked:  1,
		},
		{
			name: "happy path - stays quiet once locked",
			steps: append(
				giveUp(at(24, 0, 5)),
				failAt(at(24, 6, 20), 6*time.Hour),
				failAt(at(24, 12, 20), 6*time.Hour),
			),
			wantUnlocks: 9,
			wantLocked:  1,
		},
		{
			name: "happy path - a touch after the loop locks resumes the daily cycle",
			steps: append(
				giveUp(at(24, 0, 5)),
				loopStep{at: at(24, 6, 20), expiresAt: at(24, 7, 20), wantWait: 50 * time.Minute},
			),
			wantUnlocks: 8,
			wantMints:   1,
			wantPushes:  1,
			wantLocked:  1,
		},
		{
			name:        "happy path - locks with no notifier",
			steps:       giveUp(at(24, 0, 5)),
			wantUnlocks: 7,
			wantLocked:  1,
			noLocked:    true,
		},
		{
			name: "happy path - locks again on a later night after a touch",
			steps: append(
				append(
					giveUp(at(24, 0, 5)),
					loopStep{at: at(24, 6, 20), expiresAt: at(24, 7, 20), wantWait: 50 * time.Minute},
				),
				giveUp(at(25, 0, 5))...,
			),
			wantUnlocks: 15,
			wantMints:   1,
			wantPushes:  1,
			wantLocked:  2,
		},
		{
			name: "error - unlock fails",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					unlockErr:     errUnlock,
					wantWait:      10 * time.Second,
					wantErrPrefix: "unlocking app key",
				},
			},
			wantUnlocks: 1,
			wantMints:   0,
			wantPushes:  0,
		},
		{
			name: "error - mint fails",
			steps: []loopStep{
				{at: at(24, 12, 0), mintErr: errMint, wantWait: time.Minute, wantErrPrefix: "minting token"},
				{at: at(24, 12, 0), mintErr: errMint, wantWait: time.Minute, wantErrPrefix: "minting token"},
			},
			wantUnlocks: 1,
			wantMints:   2,
			wantPushes:  0,
		},
		{
			name: "error - push fails",
			steps: []loopStep{
				{
					at:            at(24, 12, 0),
					expiresAt:     at(24, 13, 0),
					pushErr:       errPush,
					wantWait:      time.Minute,
					wantErrPrefix: "pushing token",
				},
			},
			wantUnlocks: 1,
			wantMints:   1,
			wantPushes:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var now time.Time
			var unlockErr error
			var logs bytes.Buffer
			unlocks := 0
			locked := 0
			minter := &fakeMinter{}
			runner := &fakeRunner{}
			loop := &tokend.Loop{
				Unlock: func(_ context.Context) (tokend.Minter, error) {
					unlocks++
					if unlockErr != nil {
						return nil, unlockErr
					}
					return minter, nil
				},
				Runner: runner,
				Now:    func() time.Time { return now },
				Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
			}

			if !tt.noLocked {
				loop.Locked = func(_ context.Context) { locked++ }
			}

			for _, s := range tt.steps {
				// given
				now = s.at
				unlockErr = s.unlockErr
				minter.token = github.Token{Value: "ghs_madeup", ExpiresAt: s.expiresAt}
				minter.err = s.mintErr
				runner.err = s.pushErr

				// when
				wait, err := loop.Step(context.Background())

				// then
				assert.Equal(t, s.wantWait, wait)
				if s.wantErrPrefix == "" {
					require.NoError(t, err)
					continue
				}

				require.Error(t, err)
				assert.True(t, strings.HasPrefix(err.Error(), s.wantErrPrefix), err.Error())
				assert.NotContains(t, err.Error(), "ghs_madeup")
			}

			// then
			assert.Equal(t, tt.wantUnlocks, unlocks)
			wantHook := tt.wantLocked
			if tt.noLocked {
				wantHook = 0
			}

			assert.Equal(t, wantHook, locked)
			assert.Equal(t, tt.wantLocked, strings.Count(logs.String(), `"msg":"stopping unlock prompts"`))
			assert.Equal(t, tt.wantLocked, strings.Count(logs.String(), `"retry_in":"6h0m0s"`))
			assert.Equal(t, tt.wantMints, minter.calls)
			require.Len(t, runner.calls, tt.wantPushes)
			for _, c := range runner.calls {
				assert.Equal(t, "token-put", c.verb)
				assert.Empty(t, c.args)
				assert.Equal(t, "ghs_madeup", c.stdin)
			}
		})
	}
}

func TestLoop_Run(t *testing.T) {
	cancelOnFirst := func(_ int, _ chan<- struct{}, cancel func()) { cancel() }

	tests := []struct {
		name        string
		pushErr     error
		unlockErr   error
		react       func(calls int, wake chan<- struct{}, cancel func())
		wantPushes  int
		wantUnlocks int
	}{
		{name: "happy path - stops on cancel", react: cancelOnFirst, wantPushes: 1, wantUnlocks: 1},
		{
			name:        "happy path - stops on cancel after failed step",
			pushErr:     errPush,
			react:       cancelOnFirst,
			wantPushes:  1,
			wantUnlocks: 1,
		},
		{
			name: "happy path - steps again when the wake channel fires",
			react: func(calls int, wake chan<- struct{}, cancel func()) {
				if calls == 1 {
					wake <- struct{}{}
					return
				}

				cancel()
			},
			wantPushes:  2,
			wantUnlocks: 1,
		},
		{
			name:        "happy path - wake retries the unlock while locked",
			unlockErr:   errUnlock,
			react:       cancelOnFirst,
			wantPushes:  1,
			wantUnlocks: 2,
		},
		{
			name: "happy path - keeps waiting when nothing wakes it",
			react: func(_ int, _ chan<- struct{}, cancel func()) {
				time.AfterFunc(50*time.Millisecond, cancel)
			},
			wantPushes:  1,
			wantUnlocks: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			t.Cleanup(cancel)

			now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
			minter := &fakeMinter{token: github.Token{Value: "ghs_madeup", ExpiresAt: now.Add(time.Hour)}}
			wake := make(chan struct{}, 1)
			runner := &fakeRunner{err: tt.pushErr}
			runner.onCall = func() { tt.react(len(runner.calls), wake, cancel) }

			unlocks := 0
			loop := &tokend.Loop{
				Unlock: func(_ context.Context) (tokend.Minter, error) {
					unlocks++
					if unlocks == 1 && tt.unlockErr != nil {
						wake <- struct{}{}
						return nil, tt.unlockErr
					}

					return minter, nil
				},
				Runner: runner,
				Now:    func() time.Time { return now },
				Logger: slog.New(slog.DiscardHandler),
				Wake:   wake,
			}

			// when
			err := loop.Run(ctx)

			// then
			require.NoError(t, err)
			assert.Len(t, runner.calls, tt.wantPushes)
			assert.Equal(t, tt.wantUnlocks, unlocks)
		})
	}
}
