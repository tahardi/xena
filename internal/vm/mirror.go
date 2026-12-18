package vm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	aptMirror     = "http://mirrors.edge.kernel.org/ubuntu"
	mirrorTimeout = 15 * time.Second
)

var ErrMirror = errors.New("apt mirror not answering")

func checkMirror(ctx context.Context, client *http.Client, mirror string) error {
	ctx, cancel := context.WithTimeout(ctx, mirrorTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, mirror+"/dists/", nil)
	if err != nil {
		return fmt.Errorf("checking apt mirror %s: %w", mirror, err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("checking apt mirror %s: %w: %w", mirror, ErrMirror, err)
	}

	if err = resp.Body.Close(); err != nil {
		return fmt.Errorf("checking apt mirror %s: %w", mirror, err)
	}

	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("checking apt mirror %s: %w: %s", mirror, ErrMirror, resp.Status)
	}

	return nil
}
