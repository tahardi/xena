package audit

import (
	"context"
	"errors"
	"fmt"

	"github.com/tahardi/xena/internal/vmexec"
)

var errVMNotAnswering = errors.New("vm not answering")

func vmGuard(ctx context.Context, vm vmexec.Runner, script string) ([]byte, error) {
	if vm == nil {
		return nil, fmt.Errorf("no vm address configured: %w", errVMNotAnswering)
	}

	if _, err := vm.Run(ctx, "health", nil, nil); err != nil {
		return nil, fmt.Errorf("%w: %w", errVMNotAnswering, err)
	}

	return vm.Run(ctx, "guard", []string{script}, nil)
}
