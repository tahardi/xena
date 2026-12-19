package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"

	"github.com/tahardi/xena/internal/vmexec"
)

func PushMapleConfig(ctx context.Context, agent vmexec.Runner, path string, out io.Writer, logger *slog.Logger) error {
	content, err := mapleVMConfig(path)
	if errors.Is(err, fs.ErrNotExist) {
		logger.Info("no maple vm config on this desktop, skipping push", "path", path)

		_, _ = fmt.Fprintf(out, "no Maple VM config at %s, so the VM gets none; create it and run xena vm up\n", path)

		return nil
	}

	if err != nil {
		return err
	}

	if _, err = agent.Run(ctx, "maple-config-put", nil, bytes.NewReader(content)); err != nil {
		return fmt.Errorf("pushing maple config: %w", err)
	}

	return nil
}

func mapleVMConfig(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading maple vm config: %w", err)
	}

	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("parsing maple vm config: %w", err)
	}

	delete(fields, "remote")

	content, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding maple vm config: %w", err)
	}

	return append(content, '\n'), nil
}
