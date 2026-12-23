package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	callTimeout   = 60 * time.Second
	modeCreate    = "create"
	modeOverwrite = "overwrite"
	modeAppend    = "append"
)

var (
	ErrNoteNotFound = errors.New("note not found")
	errUnknownMode  = errors.New("unknown mode")
	errNoVault      = errors.New("no vault named")
	errNotShared    = errors.New("vault is not shared")
	errNoThreshold  = errors.New("no recall.min_similarity")
	errNoSwitch     = errors.New("no recall.enabled")
)

type Anchorhold struct {
	Bin   string
	Vault string
	Slots chan struct{}
}

func (a Anchorhold) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	return a.search(ctx, "search", "--json", "-n", strconv.Itoa(limit), "--vault", a.Vault, "--", query)
}

func (a Anchorhold) Semantic(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	return a.search(ctx, "search", "--json", "-n", strconv.Itoa(limit), "--semantic", "--chunks", "--vault", a.Vault, "--", query)
}

func (a Anchorhold) Get(ctx context.Context, rel string) (Note, error) {
	out, err := a.run(ctx, "", "get", "--json", "--vault", a.Vault, "--", rel)
	if exitCode(err) == 1 {
		return Note{}, ErrNoteNotFound
	}

	if err != nil {
		return Note{}, fmt.Errorf("getting note: %w", err)
	}

	var note Note
	if err := json.Unmarshal(out, &note); err != nil {
		return Note{}, fmt.Errorf("getting note: %w", err)
	}
	return note, nil
}

func (a Anchorhold) Write(ctx context.Context, rel, content, mode string) error {
	args := []string{"write"}
	switch mode {
	case modeCreate:
	case modeOverwrite:
		args = append(args, "--overwrite")
	default:
		return fmt.Errorf("writing note: %w", errUnknownMode)
	}

	if _, err := a.run(ctx, content, append(args, "--vault", a.Vault, "--no-index", "--", rel)...); err != nil {
		return fmt.Errorf("writing note: %w", err)
	}
	return nil
}

func (a Anchorhold) Root(ctx context.Context) (string, error) {
	out, err := a.run(ctx, "", "config", "show", "--json")
	if err != nil {
		return "", fmt.Errorf("reading vault root: %w", err)
	}

	var config struct {
		Vaults []struct {
			Name   string `json:"name"`
			Path   string `json:"path"`
			Shared bool   `json:"shared"`
		} `json:"vaults"`
	}
	if err := json.Unmarshal(out, &config); err != nil {
		return "", fmt.Errorf("reading vault root: %w", err)
	}

	for _, v := range config.Vaults {
		if v.Name != a.Vault {
			continue
		}

		if !v.Shared {
			return "", fmt.Errorf("reading vault root: %w", errNotShared)
		}
		return expandHome(v.Path)
	}
	return "", fmt.Errorf("reading vault root: %w %s", errNoVault, a.Vault)
}

func (a Anchorhold) RecallSettings(ctx context.Context) (RecallSettings, error) {
	out, err := a.run(ctx, "", "config", "show", "--json")
	if err != nil {
		return RecallSettings{}, fmt.Errorf("reading recall settings: %w", err)
	}

	var config struct {
		Recall struct {
			Enabled       *bool    `json:"enabled"`
			MinSimilarity *float64 `json:"min_similarity"`
		} `json:"recall"`
	}
	if err := json.Unmarshal(out, &config); err != nil {
		return RecallSettings{}, fmt.Errorf("reading recall settings: %w", err)
	}

	if config.Recall.Enabled == nil {
		return RecallSettings{}, fmt.Errorf("reading recall settings: %w", errNoSwitch)
	}

	if config.Recall.MinSimilarity == nil {
		return RecallSettings{}, fmt.Errorf("reading recall settings: %w", errNoThreshold)
	}
	return RecallSettings{Enabled: *config.Recall.Enabled, MinSimilarity: *config.Recall.MinSimilarity}, nil
}

func (a Anchorhold) search(ctx context.Context, args ...string) ([]SearchResult, error) {
	out, err := a.run(ctx, "", args...)
	if err != nil {
		return nil, fmt.Errorf("searching notes: %w", err)
	}

	var results []SearchResult
	if err := json.Unmarshal(out, &results); err != nil {
		return nil, fmt.Errorf("searching notes: %w", err)
	}
	return results, nil
}

func expandHome(path string) (string, error) {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return path, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("reading vault root: %w", err)
	}
	return filepath.Join(home, rest), nil
}

func (a Anchorhold) run(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	if a.Slots != nil {
		select {
		case a.Slots <- struct{}{}:
			defer func() { <-a.Slots }()
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for anchorhold: %w", ctx.Err())
		}
	}

	// The binary comes from the service's own flag, and arguments are passed without a shell.
	cmd := exec.CommandContext(ctx, a.Bin, args...) //nolint:gosec
	cmd.Stdin = strings.NewReader(stdin)

	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("running anchorhold: %w", err)
	}
	return stdout.Bytes(), nil
}

func exitCode(err error) int {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode()
	}
	return 0
}
