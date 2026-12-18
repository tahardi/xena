package main

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const quiet = 50 * time.Millisecond

func TestWakeOnHangup(t *testing.T) {
	tests := []struct {
		name      string
		hangups   int
		cancel    bool
		wantWakes int
	}{
		{name: "happy path - wakes on a hangup", hangups: 1, wantWakes: 1},
		{name: "happy path - coalesces repeated hangups", hangups: 2, wantWakes: 1},
		{name: "happy path - stops on cancel", hangups: 1, cancel: true, wantWakes: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			hangup := make(chan os.Signal, tt.hangups)
			wake := wakeOnHangup(ctx, hangup)

			if tt.cancel {
				cancel()
				time.Sleep(quiet)
			}

			// when
			for range tt.hangups {
				hangup <- syscall.SIGHUP
			}

			time.Sleep(quiet)

			// then
			wakes := 0
			for len(wake) > 0 {
				<-wake
				wakes++
			}

			require.Equal(t, tt.wantWakes, wakes)
		})
	}
}
