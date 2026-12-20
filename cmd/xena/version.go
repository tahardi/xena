package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/health"
)

const (
	xenaURL            = "https://github.com/tahardi/xena.git"
	releaseTimeout     = 30 * time.Second
	versionJSONVersion = 1
)

var (
	errNoRelease   = errors.New("no v* release tags")
	releasePattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
)

type versionJSON struct {
	Version         int    `json:"version"`
	Installed       string `json:"installed"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	Error           string `json:"error,omitempty"`
}

func runVersion(ctx context.Context, args []string, out io.Writer, installed string, run health.Command) error {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parsing version flags: %w", err)
	}

	if !*asJSON {
		_, err := fmt.Fprintln(out, installed)
		return err
	}

	result := versionJSON{Version: versionJSONVersion, Installed: installed}

	latest, err := latestRelease(ctx, run)
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Latest = latest
		result.UpdateAvailable = updateAvailable(installed, latest)
	}

	return json.NewEncoder(out).Encode(result)
}

func latestRelease(ctx context.Context, run health.Command) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()

	out, err := run(ctx, "git", "ls-remote", "--tags", "--refs", xenaURL)

	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		reason, _, _ := strings.Cut(strings.TrimSpace(string(exitErr.Stderr)), "\n")
		return "", fmt.Errorf("finding latest xena release: %w: %s", err, reason)
	}

	if err != nil {
		return "", fmt.Errorf("finding latest xena release: %w", err)
	}

	var tags []string
	for line := range strings.Lines(string(out)) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		tag := strings.TrimPrefix(ref, "refs/tags/")
		if _, ok := parseRelease(tag); ok {
			tags = append(tags, tag)
		}
	}

	if len(tags) == 0 {
		return "", fmt.Errorf("finding latest xena release: %w", errNoRelease)
	}

	return slices.MaxFunc(tags, compareReleases), nil
}

func updateAvailable(installed, latest string) bool {
	if _, ok := parseRelease(installed); !ok {
		return false
	}

	if _, ok := parseRelease(latest); !ok {
		return false
	}

	return compareReleases(latest, installed) > 0
}

func compareReleases(a, b string) int {
	pa, _ := parseRelease(a)
	pb, _ := parseRelease(b)

	return slices.Compare(pa[:], pb[:])
}

func parseRelease(tag string) ([3]int, bool) {
	match := releasePattern.FindStringSubmatch(tag)
	if match == nil {
		return [3]int{}, false
	}

	var parts [3]int
	for i := range parts {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return [3]int{}, false
		}

		parts[i] = n
	}

	return parts, true
}
