package main

import (
	"context"
	"os"
)

func wakeOnHangup(ctx context.Context, hangup <-chan os.Signal) <-chan struct{} {
	wake := make(chan struct{}, 1)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-hangup:
			}

			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()

	return wake
}
