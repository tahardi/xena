package expose

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/tahardi/xena/internal/config"
)

const (
	stateVersion = 1
	stateMode    = 0o644
	maxPort      = 65535
	sshPort      = 22
)

var (
	ErrVMCut           = errors.New("VM network is cut")
	ErrInvalidPort     = errors.New("invalid port")
	ErrReservedPort    = errors.New("reserved port")
	ErrInvalidHours    = errors.New("invalid hours")
	ErrInvalidInstance = errors.New("invalid instance")
)

var instancePattern = regexp.MustCompile(`^([0-9]+)-([0-9]+)$`)

type Firewall interface {
	IsCut(ctx context.Context, vmAddr string) (bool, error)
	Expose(ctx context.Context, port int, from, vmAddr string, ttl time.Duration) error
	Unexpose(ctx context.Context, port int) error
	UnexposeAll(ctx context.Context) error
}

type Exposure struct {
	Port      int       `yaml:"port"`
	From      string    `yaml:"from"`
	ExpiresAt time.Time `yaml:"expires_at"`
}

type State struct {
	Version int        `yaml:"version"`
	Exposed []Exposure `yaml:"exposed"`
}

type Exposer struct {
	firewall  Firewall
	statePath string
	from      string
	vmAddr    string
	maxHours  int
	now       func() time.Time
}

func NewExposer(
	firewall Firewall,
	statePath string,
	from string,
	vmAddr string,
	maxHours int,
	now func() time.Time,
) *Exposer {
	return &Exposer{
		firewall:  firewall,
		statePath: statePath,
		from:      from,
		vmAddr:    vmAddr,
		maxHours:  maxHours,
		now:       now,
	}
}

func (e *Exposer) Open(ctx context.Context, port, hours int) (Exposure, error) {
	if err := ValidatePort(port); err != nil {
		return Exposure{}, err
	}

	if err := ValidateHours(hours, e.maxHours); err != nil {
		return Exposure{}, err
	}

	now := e.now().UTC()
	entries, _, err := load(e.statePath, now)
	if err != nil {
		return Exposure{}, err
	}

	cut, err := e.firewall.IsCut(ctx, e.vmAddr)
	if err != nil {
		return Exposure{}, fmt.Errorf("checking cut: %w", err)
	}

	if cut {
		return Exposure{}, fmt.Errorf("refusing to expose port %d: %w", port, ErrVMCut)
	}

	if err := e.firewall.Unexpose(ctx, port); err != nil {
		return Exposure{}, fmt.Errorf("unexposing port %d: %w", port, err)
	}

	others := withoutPort(entries, port)
	entry := Exposure{Port: port, From: e.from, ExpiresAt: now.Add(time.Duration(hours) * time.Hour)}
	if err := save(e.statePath, append(slices.Clone(others), entry)); err != nil {
		return Exposure{}, err
	}

	ttl := time.Duration(hours) * time.Hour
	if err := e.firewall.Expose(ctx, port, e.from, e.vmAddr, ttl); err != nil {
		return Exposure{}, errors.Join(fmt.Errorf("exposing port %d: %w", port, err), save(e.statePath, others))
	}

	return entry, nil
}

func (e *Exposer) Close(ctx context.Context, port int) error {
	if err := ValidatePort(port); err != nil {
		return err
	}

	var fwErr error
	if err := e.firewall.Unexpose(ctx, port); err != nil {
		fwErr = fmt.Errorf("unexposing port %d: %w", port, err)
	}

	return errors.Join(fwErr, e.remove(func(entries []Exposure) []Exposure { return withoutPort(entries, port) }))
}

func (e *Exposer) CloseAll(ctx context.Context) error {
	var fwErr error
	if err := e.firewall.UnexposeAll(ctx); err != nil {
		fwErr = fmt.Errorf("unexposing all: %w", err)
	}

	return errors.Join(fwErr, e.remove(func([]Exposure) []Exposure { return nil }))
}

func (e *Exposer) remove(keep func([]Exposure) []Exposure) error {
	entries, found, err := load(e.statePath, e.now().UTC())
	if err != nil {
		return err
	}

	if !found {
		return nil
	}

	return save(e.statePath, keep(entries))
}

func ValidatePort(port int) error {
	if port < 1 || port > maxPort {
		return fmt.Errorf("checking port %d: %w", port, ErrInvalidPort)
	}

	if port == sshPort {
		return fmt.Errorf("checking port %d: %w", port, ErrReservedPort)
	}

	return nil
}

func ValidateHours(hours, maxHours int) error {
	if hours < 1 || hours > maxHours {
		return fmt.Errorf("checking hours %d against max %d: %w", hours, maxHours, ErrInvalidHours)
	}

	return nil
}

func ParseInstance(s string, maxHours int) (int, int, error) {
	match := instancePattern.FindStringSubmatch(s)
	if match == nil {
		return 0, 0, fmt.Errorf("parsing instance %q: %w", s, ErrInvalidInstance)
	}

	port, portErr := strconv.Atoi(match[1])
	hours, hoursErr := strconv.Atoi(match[2])
	if portErr != nil || hoursErr != nil {
		return 0, 0, fmt.Errorf("parsing instance %q: %w", s, ErrInvalidInstance)
	}

	if err := ValidatePort(port); err != nil {
		return 0, 0, err
	}

	if err := ValidateHours(hours, maxHours); err != nil {
		return 0, 0, err
	}

	return port, hours, nil
}

func List(path string, now time.Time) ([]Exposure, error) {
	entries, _, err := load(path, now)

	return entries, err
}

func load(path string, now time.Time) ([]Exposure, bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}

	state, err := config.Load[State](path, stateVersion, nil)
	if err != nil {
		return nil, true, fmt.Errorf("loading exposures: %w", err)
	}

	var live []Exposure
	for _, entry := range state.Exposed {
		if entry.ExpiresAt.After(now) {
			live = append(live, entry)
		}
	}

	return live, true, nil
}

func save(path string, entries []Exposure) error {
	data, err := yaml.Marshal(State{Version: stateVersion, Exposed: entries})
	if err != nil {
		return fmt.Errorf("saving exposures: %w", err)
	}

	if err := config.WriteAtomic(path, data, stateMode); err != nil {
		return fmt.Errorf("saving exposures: %w", err)
	}

	return nil
}

func withoutPort(entries []Exposure, port int) []Exposure {
	var out []Exposure
	for _, entry := range entries {
		if entry.Port != port {
			out = append(out, entry)
		}
	}

	return out
}
