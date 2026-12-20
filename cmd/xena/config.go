package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/notify"
	"github.com/tahardi/xena/internal/secrets"
)

const (
	configJSONVersion = 1
	configStdinLimit  = 1 << 20
	newConfigMode     = 0o600

	githubAppTouchReason = "change the GitHub App settings"
)

var (
	errConfigUsage = errors.New(
		"usage: xena config show --json | xena config set audit|backup|inventory|github-app",
	)
	errUnknownConfigFile = errors.New("unknown config file")
	errConfigTrailing    = errors.New("unexpected data after the settings")
	errConfigTooLarge    = errors.New("settings on stdin are larger than 1 MiB")
)

type configDeps struct {
	dir     string
	in      io.Reader
	out     io.Writer
	touch   func(ctx context.Context) error
	restart func(ctx context.Context) error
}

func newConfigDeps(out io.Writer, logger *slog.Logger) configDeps {
	return configDeps{
		dir: config.ConfigDir(),
		in:  os.Stdin,
		out: out,
		touch: func(ctx context.Context) error {
			store, err := secrets.NewDefaultStore()
			if err != nil {
				return fmt.Errorf("building secrets store: %w", err)
			}

			store.Prompt = nil
			store.KillGroup = true
			desktop := notify.Desktop{Run: notify.ExecRun}
			_, err = newTouchStore(store, desktop, githubAppTouchReason, os.Stderr, logger).Get(ctx, "touch-check")

			return err
		},
		restart: restartTokend,
	}
}

func runConfig(ctx context.Context, args []string, deps configDeps) error {
	switch {
	case len(args) == 2 && args[0] == "show" && args[1] == "--json":
		return showConfig(deps)
	case len(args) == 2 && args[0] == "set":
		return setConfig(ctx, args[1], deps)
	default:
		return errConfigUsage
	}
}

func showConfig(deps configDeps) error {
	files := map[string]configEntry{}
	for _, f := range configFiles() {
		path := filepath.Join(deps.dir, f.name+".yaml")
		entry := configEntry{Path: path}

		if _, err := os.Stat(path); err == nil {
			entry.Exists = true
		}

		settings, err := f.load(path)
		if err != nil {
			entry.Error = err.Error()
			files[f.name] = entry

			continue
		}

		if entry.Settings, err = json.Marshal(settings); err != nil {
			return fmt.Errorf("encoding %s settings: %w", f.name, err)
		}

		files[f.name] = entry
	}

	return json.NewEncoder(deps.out).Encode(configShown{Version: configJSONVersion, Files: files})
}

func setConfig(ctx context.Context, name string, deps configDeps) error {
	f, err := findConfigFile(name)
	if err != nil {
		return err
	}

	input, err := io.ReadAll(io.LimitReader(deps.in, configStdinLimit+1))
	if err != nil {
		return fmt.Errorf("reading %s settings from stdin: %w", name, err)
	}

	if len(input) > configStdinLimit {
		return fmt.Errorf("reading %s settings from stdin: %w", name, errConfigTooLarge)
	}

	settings := f.fresh()
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(settings); err != nil {
		return fmt.Errorf("decoding %s settings from stdin: %w", name, err)
	}

	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("decoding %s settings from stdin: %w", name, errConfigTrailing)
	}

	data, err := yaml.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encoding %s settings: %w", name, err)
	}

	if err := checkConfig(f, deps.dir, data); err != nil {
		return fmt.Errorf("checking %s settings: %w", name, err)
	}

	if name == githubAppConfig {
		if err := deps.touch(ctx); err != nil {
			return fmt.Errorf("confirming touch for %s: %w", name, err)
		}
	}

	path := filepath.Join(deps.dir, f.name+".yaml")
	backupPath, mode, err := backupConfig(path)
	if err != nil {
		return fmt.Errorf("backing up %s: %w", name, err)
	}

	if err := config.WriteAtomic(path, data, mode); err != nil {
		return fmt.Errorf("saving %s: %w", name, err)
	}

	restarted := false
	if name == githubAppConfig {
		if err := deps.restart(ctx); err != nil {
			return fmt.Errorf("restarting xena-tokend after saving %s: %w", name, err)
		}

		restarted = true
		_, _ = fmt.Fprintln(os.Stderr, tokendTouch)
	}

	saved := configSaved{Version: configJSONVersion, Saved: path, Backup: backupPath, TokendRestarted: restarted}

	return json.NewEncoder(deps.out).Encode(saved)
}

func findConfigFile(name string) (configFile, error) {
	for _, f := range configFiles() {
		if f.name == name {
			return f, nil
		}
	}

	return configFile{}, fmt.Errorf("%w: %s", errUnknownConfigFile, name)
}

func checkConfig(f configFile, dir string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "."+f.name+".yaml.check-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	_, err = f.load(tmp.Name())

	return err
}

func backupConfig(path string) (string, os.FileMode, error) {
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", newConfigMode, nil
	}

	if err != nil {
		return "", 0, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", 0, err
	}

	backupPath := path + ".bak"
	mode := info.Mode().Perm()
	if err := config.WriteAtomic(backupPath, old, mode); err != nil {
		return "", 0, err
	}

	return backupPath, mode, nil
}
