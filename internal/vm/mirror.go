package vm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const mirrorTimeout = 15 * time.Second

var (
	ErrMirror = errors.New("apt mirror not answering")

	aptMirrors = []string{
		"http://archive.ubuntu.com/ubuntu",
		"http://us.archive.ubuntu.com/ubuntu",
		"http://mirrors.edge.kernel.org/ubuntu",
	}
)

func (m *Machine) orderMirrors(ctx context.Context, client *http.Client) ([]string, error) {
	errs := make([]error, len(aptMirrors))

	var wg sync.WaitGroup
	for i, mirror := range aptMirrors {
		wg.Go(func() {
			errs[i] = checkMirror(ctx, client, mirror)
		})
	}

	wg.Wait()

	var up, down []string
	for i, mirror := range aptMirrors {
		if errs[i] != nil {
			m.logger.Warn("putting apt mirror last", "error", errs[i])
			down = append(down, mirror)
			continue
		}

		up = append(up, mirror)
	}

	if len(up) == 0 {
		return nil, errors.Join(errs...)
	}

	return append(up, down...), nil
}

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

func mirrorList(mirrors []string) string {
	if len(mirrors) == 0 {
		mirrors = aptMirrors
	}

	return strings.Join(mirrors, "\n") + "\n"
}
