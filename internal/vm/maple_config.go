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
	"maps"
	"os"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/vmexec"
)

var errNotJSONObject = errors.New("not a JSON object")

func PushMapleConfig(
	ctx context.Context,
	agent vmexec.Runner,
	hostPath string,
	overlayPath string,
	out io.Writer,
	logger *slog.Logger,
) error {
	content, err := mapleVMConfig(hostPath, overlayPath)

	var pathErr *fs.PathError
	if errors.Is(err, fs.ErrNotExist) && errors.As(err, &pathErr) {
		logger.Info("maple config missing on this desktop, skipping push", "path", pathErr.Path)

		name := "Maple VM config"
		if pathErr.Path == hostPath {
			name = "Maple config"
		}

		_, _ = fmt.Fprintf(
			out,
			"no %s at %s, so the VM keeps its own; create it and run xena vm up\n",
			name,
			pathErr.Path,
		)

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

func (m *Machine) RefreshMaple(ctx context.Context, agent vmexec.Runner, repos []string, out io.Writer) error {
	state, err := m.State(ctx)
	if err != nil {
		return err
	}

	if state != StateRunning && state != stateIdle {
		m.logger.Info("vm not running, skipping maple refresh", "state", state)
		_, _ = fmt.Fprintln(out, "the vm is not running, so its Maple config and repos were not refreshed")
		return nil
	}

	return errors.Join(
		PushMapleConfig(ctx, agent, config.MapleConfig(), config.MapleVMConfig(), out, m.logger),
		CloneRepos(ctx, agent, repos, config.MapleConfig(), out, m.logger),
	)
}

func mapleVMConfig(hostPath, overlayPath string) ([]byte, error) {
	fields, err := readConfigFields(hostPath, "maple config")
	if err != nil {
		return nil, err
	}

	overlay, err := readConfigFields(overlayPath, "maple vm config")
	if err != nil {
		return nil, err
	}

	maps.Copy(fields, overlay)
	delete(fields, "remote")
	delete(fields, "base")

	content, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding maple vm config: %w", err)
	}

	return append(content, '\n'), nil
}

func readConfigFields(path, name string) (map[string]json.RawMessage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}

	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}

	if fields == nil {
		return nil, fmt.Errorf("parsing %s: %w", name, errNotJSONObject)
	}

	return fields, nil
}
