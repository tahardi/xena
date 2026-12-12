package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/tahardi/xena/internal/expose"
)

const (
	testIPhoneAddr = "192.168.1.50"
	exposeVMConfig = "version: 1\n" +
		"network:\n  vm_address: " + testVMAddr + "\n" +
		"expose:\n  iphone_address: \"" + testIPhoneAddr + "\"\n  default_hours: 4\n  max_hours: 8\n"
)

var errFakeStart = errors.New("fake start failure")

type fakeUnits struct {
	err     error
	started []string
}

func (f *fakeUnits) Start(_ context.Context, unit string) error {
	f.started = append(f.started, unit)

	return f.err
}

type fakeBackend struct {
	calls []string
}

func (f *fakeBackend) Cut(_ context.Context, vmAddr string) error {
	f.calls = append(f.calls, "Cut "+vmAddr)

	return nil
}

func (f *fakeBackend) Resume(_ context.Context, vmAddr string) error {
	f.calls = append(f.calls, "Resume "+vmAddr)

	return nil
}

func (f *fakeBackend) IsCut(_ context.Context, vmAddr string) (bool, error) {
	f.calls = append(f.calls, "IsCut "+vmAddr)

	return false, nil
}

func (f *fakeBackend) Expose(_ context.Context, port int, from, vmAddr string, ttl time.Duration) error {
	f.calls = append(f.calls, fmt.Sprintf("Expose %d %s %s %s", port, from, vmAddr, ttl))

	return nil
}

func (f *fakeBackend) Unexpose(_ context.Context, port int) error {
	f.calls = append(f.calls, fmt.Sprintf("Unexpose %d", port))

	return nil
}

func (f *fakeBackend) UnexposeAll(_ context.Context) error {
	f.calls = append(f.calls, "UnexposeAll")

	return nil
}

func setupExposeEnv(t *testing.T, vmConfig string) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XENA_REPO_CONFIG_DIR", dir)
	t.Setenv("XENA_CUT_MARKER", filepath.Join(dir, "cut"))
	t.Setenv("XENA_EXPOSE_STATE_DIR", dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "vm.yaml"), []byte(vmConfig), 0o644))

	return dir
}

func seedExposures(t *testing.T, path string, ports ...int) {
	t.Helper()

	entries := make([]expose.Exposure, 0, len(ports))
	for _, port := range ports {
		entries = append(entries, expose.Exposure{
			Port:      port,
			From:      testIPhoneAddr,
			ExpiresAt: time.Now().Add(time.Hour),
		})
	}

	data, err := yaml.Marshal(expose.State{Version: 1, Exposed: entries})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

func TestRunExpose(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		startErr    error
		cut         bool
		noConfig    bool
		wantStarted []string
		wantOut     string
		wantErr     error
		wantPrefix  string
	}{
		{
			name:        "happy path - default hours",
			args:        []string{"8081"},
			wantStarted: []string{"xena-expose@8081-4.service"},
			wantOut:     "exposed port 8081 to 192.168.1.50 for 4h\n",
		},
		{
			name:        "happy path - hours after port",
			args:        []string{"8081", "--hours", "2"},
			wantStarted: []string{"xena-expose@8081-2.service"},
			wantOut:     "exposed port 8081 to 192.168.1.50 for 2h\n",
		},
		{
			name:        "happy path - hours before port",
			args:        []string{"--hours", "2", "8081"},
			wantStarted: []string{"xena-expose@8081-2.service"},
			wantOut:     "exposed port 8081 to 192.168.1.50 for 2h\n",
		},
		{name: "error - no args", wantErr: errExposeUsage, wantPrefix: "usage: xena expose PORT [--hours N]"},
		{name: "error - port not a number", args: []string{"abc"}, wantErr: expose.ErrInvalidPort},
		{name: "error - reserved port", args: []string{"22"}, wantErr: expose.ErrReservedPort},
		{name: "error - too many hours", args: []string{"8081", "--hours", "9"}, wantErr: expose.ErrInvalidHours},
		{name: "error - two ports", args: []string{"8081", "9000"}, wantErr: errExposeUsage},
		{name: "error - vm cut", args: []string{"8081"}, cut: true, wantErr: expose.ErrVMCut},
		{name: "error - hours not a number", args: []string{"8081", "--hours", "x"}, wantErr: errExposeUsage},
		{name: "error - help", args: []string{"--help"}, wantErr: errExposeUsage},
		{
			name:       "error - missing vm config",
			args:       []string{"8081"},
			noConfig:   true,
			wantErr:    os.ErrNotExist,
			wantPrefix: "loading vm config",
		},
		{
			name:        "error - starter fails",
			args:        []string{"8081"},
			startErr:    errFakeStart,
			wantStarted: []string{"xena-expose@8081-4.service"},
			wantErr:     errFakeStart,
			wantPrefix:  "starting xena-expose@8081-4.service",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			dir := setupExposeEnv(t, exposeVMConfig)
			if tt.noConfig {
				require.NoError(t, os.Remove(filepath.Join(dir, "vm.yaml")))
			}

			if tt.cut {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "cut"), nil, 0o644))
			}

			units := &fakeUnits{err: tt.startErr}
			var out bytes.Buffer

			// when
			err := runExpose(t.Context(), tt.args, units, &out)

			// then
			assert.Equal(t, tt.wantStarted, units.started)

			if tt.wantErr == nil {
				require.NoError(t, err)
				assert.Equal(t, tt.wantOut, out.String())
				return
			}

			require.ErrorIs(t, err, tt.wantErr)
			assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
			assert.Empty(t, out.String())
		})
	}
}

func TestRunUnexpose(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantStarted []string
		wantErr     error
		wantPrefix  string
	}{
		{name: "happy path - port", args: []string{"8081"}, wantStarted: []string{"xena-unexpose@8081.service"}},
		{name: "error - no args", wantErr: errUnexposeUsage, wantPrefix: "usage: xena unexpose PORT"},
		{name: "error - two ports", args: []string{"8081", "9000"}, wantErr: errUnexposeUsage},
		{name: "error - port zero", args: []string{"0"}, wantErr: expose.ErrInvalidPort},
		{name: "error - port not a number", args: []string{"abc"}, wantErr: expose.ErrInvalidPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			units := &fakeUnits{}

			// when
			err := runUnexpose(t.Context(), tt.args, units)

			// then
			assert.Equal(t, tt.wantStarted, units.started)

			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, tt.wantErr)
			assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
		})
	}
}

func TestRunFirewallExpose(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		vmConfig   string
		wantCalls  []string
		wantErr    error
		wantPrefix string
		seeded     bool
		wantPorts  []int
	}{
		{
			name: "happy path - expose",
			args: []string{"expose", "8081-4"},
			wantCalls: []string{
				"IsCut " + testVMAddr,
				"Unexpose 8081",
				"Expose 8081 " + testIPhoneAddr + " " + testVMAddr + " 4h0m0s",
			},
			wantPorts: []int{8081},
		},
		{name: "error - reserved port", args: []string{"expose", "22-4"}, wantErr: expose.ErrReservedPort},
		{name: "error - too many hours", args: []string{"expose", "8081-9"}, wantErr: expose.ErrInvalidHours},
		{name: "error - bad instance", args: []string{"expose", "8081"}, wantErr: expose.ErrInvalidInstance},
		{name: "error - expose without instance", args: []string{"expose"}, wantErr: errFirewallUsage},
		{
			name:      "happy path - unexpose",
			args:      []string{"unexpose", "8081"},
			seeded:    true,
			wantCalls: []string{"Unexpose 8081"},
			wantPorts: []int{19000},
		},
		{name: "error - unexpose bad port", args: []string{"unexpose", "abc"}, wantErr: expose.ErrInvalidPort},
		{
			name:    "error - unexpose extra argument",
			args:    []string{"unexpose", "8081", "9000"},
			seeded:  true,
			wantErr: errFirewallUsage,
			wantPorts: []int{
				8081,
				19000,
			},
		},
		{
			name:      "happy path - unexpose-all",
			args:      []string{"unexpose-all"},
			seeded:    true,
			wantCalls: []string{"UnexposeAll"},
		},
		{
			name:      "happy path - cut closes exposures",
			args:      []string{"cut"},
			seeded:    true,
			wantCalls: []string{"Cut " + testVMAddr, "UnexposeAll"},
		},
		{
			name:       "error - bad iphone address",
			args:       []string{"expose", "8081-4"},
			vmConfig:   strings.Replace(exposeVMConfig, testIPhoneAddr, "not-an-ip", 1),
			wantPrefix: "parsing iphone address",
		},
		{
			name:       "error - bad vm address",
			args:       []string{"expose", "8081-4"},
			vmConfig:   strings.Replace(exposeVMConfig, testVMAddr, "not-an-ip", 1),
			wantPrefix: "parsing vm address",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			vmConfig := tt.vmConfig
			if vmConfig == "" {
				vmConfig = exposeVMConfig
			}

			dir := setupExposeEnv(t, vmConfig)
			statePath := filepath.Join(dir, "exposed.yaml")
			if tt.seeded {
				seedExposures(t, statePath, 8081, 19000)
			}

			fw := &fakeBackend{}

			// when
			err := firewallCommand(t.Context(), tt.args, fw, slog.New(slog.DiscardHandler))

			// then
			assert.Equal(t, tt.wantCalls, fw.calls)

			if tt.wantErr == nil && tt.wantPrefix == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)

				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
			}

			entries, listErr := expose.List(statePath, time.Now())
			require.NoError(t, listErr)

			var ports []int
			for _, entry := range entries {
				ports = append(ports, entry.Port)
				assert.Equal(t, testIPhoneAddr, entry.From)
			}

			assert.Equal(t, tt.wantPorts, ports)
		})
	}
}
