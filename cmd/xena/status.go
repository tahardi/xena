package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/health"
	"github.com/tahardi/xena/internal/vm"
	"github.com/tahardi/xena/internal/watch"
)

const (
	statusVersion = 1
	alertDays     = 90
	heartbeatMode = 0o640
	resultVersion = 1
	guardMaxAge   = 72 * time.Hour
	auditMaxAge   = 72 * time.Hour
	maxClockSkew  = 5 * time.Minute
)

type statusJSON struct {
	Version    int             `json:"version"`
	Cut        bool            `json:"cut"`
	Health     []health.Result `json:"health"`
	Alerts     []statusAlert   `json:"alerts"`
	Guard      statusGuard     `json:"guard"`
	Audit      statusAudit     `json:"audit"`
	VMVersions *vm.Installed   `json:"vm_versions"`
}

type statusAlert struct {
	Time     time.Time `json:"time"`
	Rule     string    `json:"rule"`
	Severity string    `json:"severity"`
}

type statusGuard struct {
	LastRun string `json:"last_run"`
	Passed  bool   `json:"passed"`
}

type statusAudit struct {
	LastRun string `json:"last_run"`
	Drift   int    `json:"drift"`
}

func runStatus(
	ctx context.Context,
	logger *slog.Logger,
	args []string,
	out io.Writer,
	checks []health.Check,
) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parsing status flags: %w", err)
	}

	status, err := buildStatus(
		ctx,
		logger,
		health.Run(ctx, checks),
		config.CutMarker(),
		filepath.Join(config.GatewayLogDir(), "maple-session"),
		time.Now(),
	)
	if err != nil {
		return err
	}

	if *asJSON {
		return json.NewEncoder(out).Encode(status)
	}

	return printStatus(out, status)
}

func buildStatus(
	_ context.Context,
	logger *slog.Logger,
	results []health.Result,
	cutMarker string,
	heartbeat string,
	now time.Time,
) (statusJSON, error) {
	touchHeartbeat(logger, heartbeat, now)

	status := statusJSON{
		Version: statusVersion,
		Health:  append([]health.Result{}, results...),
		Alerts:  []statusAlert{},
	}

	if _, err := os.Stat(cutMarker); err == nil {
		status.Cut = true
	}

	alerts, err := watch.ReadAlerts(config.WatchStateDir(), now.AddDate(0, 0, -alertDays))
	if err != nil {
		return statusJSON{}, err
	}

	ack, err := watch.LoadAck(filepath.Join(config.StateDir(), "alerts-ack.yaml"))
	if err != nil {
		return statusJSON{}, fmt.Errorf("reading alerts: %w", err)
	}

	for _, a := range watch.Unacknowledged(alerts, ack.AckedThrough) {
		status.Alerts = append(status.Alerts, statusAlert{Time: a.Time, Rule: a.Rule, Severity: a.Severity})
	}

	found, err := readLast(filepath.Join(config.StateDir(), "guard", "last.json"), &status.Guard)
	if err != nil {
		return statusJSON{}, fmt.Errorf("reading guard result: %w", err)
	}

	if result, bad := guardHealth(status.Guard, found, now); bad {
		status.Health = append(status.Health, result)
	}

	found, err = readLast(filepath.Join(config.StateDir(), "audit", "last.json"), &status.Audit)
	if err != nil {
		return statusJSON{}, fmt.Errorf("reading audit result: %w", err)
	}

	if result, bad := lastRunHealth("audit", found, status.Audit.LastRun, auditMaxAge, now); bad {
		status.Health = append(status.Health, result)
	}

	recipe, err := vm.ReadRecipe(vm.RecipePath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return statusJSON{}, err
	}

	if recipe.Installed != (vm.Installed{}) {
		status.VMVersions = &recipe.Installed
	}

	return status, nil
}

func guardHealth(g statusGuard, found bool, now time.Time) (health.Result, bool) {
	if found && !g.Passed {
		return health.Result{Name: "guard", Detail: "last run failed"}, true
	}

	return lastRunHealth("guard", found, g.LastRun, guardMaxAge, now)
}

func lastRunHealth(
	name string,
	found bool,
	lastRun string,
	maxAge time.Duration,
	now time.Time,
) (health.Result, bool) {
	if !found {
		return health.Result{Name: name, Detail: "never run"}, true
	}

	ranAt, err := time.Parse(time.RFC3339Nano, lastRun)
	if err != nil {
		return health.Result{Name: name, Detail: "last run time unreadable"}, true
	}

	age := now.Sub(ranAt)
	if age < -maxClockSkew {
		return health.Result{Name: name, Detail: "last run time is in the future"}, true
	}

	if age > maxAge {
		return health.Result{Name: name, Detail: fmt.Sprintf("last run %dh ago", int(age.Hours()))}, true
	}

	return health.Result{}, false
}

func touchHeartbeat(logger *slog.Logger, path string, now time.Time) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, heartbeatMode)
	if err == nil {
		err = f.Close()
	}
	if err == nil {
		err = os.Chtimes(path, now, now)
	}
	if err != nil {
		logger.Warn("touching heartbeat", "path", path, "error", err)
	}
}

func readLast(path string, into any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return false, err
	}

	switch {
	case head.Version == 0:
		return false, config.ErrMissingVersion
	case head.Version != resultVersion:
		return false, fmt.Errorf("checking version %d: %w", head.Version, config.ErrUnknownVersion)
	}

	return true, json.Unmarshal(data, into)
}

func printStatus(out io.Writer, s statusJSON) error {
	if err := printResults(out, s.Health); err != nil {
		return err
	}

	lines := []string{fmt.Sprintf("cut: %t", s.Cut)}
	for _, a := range s.Alerts {
		lines = append(lines, fmt.Sprintf("alert: %s %s %s", a.Time.Format(time.RFC3339), a.Rule, a.Severity))
	}
	guard, audit := "guard: never run", "audit: never run"
	if s.Guard.LastRun != "" {
		guard = fmt.Sprintf("guard: last run %s, passed %t", s.Guard.LastRun, s.Guard.Passed)
	}

	if s.Audit.LastRun != "" {
		audit = fmt.Sprintf("audit: last run %s, drift %d", s.Audit.LastRun, s.Audit.Drift)
	}

	lines = append(lines, guard, audit)

	for _, line := range lines {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}

	return nil
}
