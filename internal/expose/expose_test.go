package expose_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/tahardi/xena/internal/config"
	"github.com/tahardi/xena/internal/expose"
)

const (
	testFrom     = "192.168.1.50"
	testVMAddr   = "192.168.150.10"
	testMaxHours = 8
)

var (
	errFake = errors.New("fake failure")
	testNow = time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
)

type fakeFirewall struct {
	cut         bool
	cutErr      error
	exposeErr   error
	unexposeErr error
	unexposeAll error
	calls       []string
}

func (f *fakeFirewall) IsCut(_ context.Context, vmAddr string) (bool, error) {
	f.calls = append(f.calls, "IsCut "+vmAddr)

	return f.cut, f.cutErr
}

func (f *fakeFirewall) Expose(_ context.Context, port int, from, vmAddr string, ttl time.Duration) error {
	f.calls = append(f.calls, fmt.Sprintf("Expose %d %s %s %s", port, from, vmAddr, ttl))

	return f.exposeErr
}

func (f *fakeFirewall) Unexpose(_ context.Context, port int) error {
	f.calls = append(f.calls, fmt.Sprintf("Unexpose %d", port))

	return f.unexposeErr
}

func (f *fakeFirewall) UnexposeAll(_ context.Context) error {
	f.calls = append(f.calls, "UnexposeAll")

	return f.unexposeAll
}

func at(hour int) time.Time {
	return time.Date(2026, 10, 1, hour, 0, 0, 0, time.UTC)
}

func writeState(t *testing.T, path string, entries ...expose.Exposure) {
	t.Helper()

	data, err := yaml.Marshal(expose.State{Version: 1, Exposed: entries})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

func readState(t *testing.T, path string) []expose.Exposure {
	t.Helper()

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)

	var state expose.State
	require.NoError(t, yaml.Unmarshal(data, &state))

	if len(state.Exposed) == 0 {
		return nil
	}

	return state.Exposed
}

func newExposer(fw expose.Firewall, path string) *expose.Exposer {
	return expose.NewExposer(fw, path, testFrom, testVMAddr, testMaxHours, func() time.Time { return testNow })
}

func TestParseInstance(t *testing.T) {
	tests := []struct {
		input     string
		wantPort  int
		wantHours int
		wantErr   error
	}{
		{input: "8081-4", wantPort: 8081, wantHours: 4},
		{input: "19000-1", wantPort: 19000, wantHours: 1},
		{input: "8081", wantErr: expose.ErrInvalidInstance},
		{input: "8081-", wantErr: expose.ErrInvalidInstance},
		{input: "-4", wantErr: expose.ErrInvalidInstance},
		{input: "8081-4-1", wantErr: expose.ErrInvalidInstance},
		{input: "abc-4", wantErr: expose.ErrInvalidInstance},
		{input: "8081-x", wantErr: expose.ErrInvalidInstance},
		{input: "+8081-4", wantErr: expose.ErrInvalidInstance},
		{input: "99999999999999999999-4", wantErr: expose.ErrInvalidInstance},
		{input: "0-4", wantErr: expose.ErrInvalidPort},
		{input: "65536-4", wantErr: expose.ErrInvalidPort},
		{input: "22-4", wantErr: expose.ErrReservedPort},
		{input: "8081-0", wantErr: expose.ErrInvalidHours},
		{input: "8081-9", wantErr: expose.ErrInvalidHours},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			// when
			port, hours, err := expose.ParseInstance(tt.input, testMaxHours)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantPort, port)
			assert.Equal(t, tt.wantHours, hours)
		})
	}
}

func exposeCall(port int, hours string) string {
	return fmt.Sprintf("Expose %d %s %s %s", port, testFrom, testVMAddr, hours)
}

func TestExposer_Open(t *testing.T) {
	both := []expose.Exposure{
		{Port: 8081, From: testFrom, ExpiresAt: at(11)},
		{Port: 19000, From: testFrom, ExpiresAt: at(12)},
	}
	tests := []struct {
		name        string
		state       []expose.Exposure
		rawState    string
		missingDir  bool
		fw          fakeFirewall
		port        int
		hours       int
		wantErr     error
		wantPrefix  string
		wantCalls   []string
		wantEntries []expose.Exposure
	}{
		{
			name:        "happy path - empty state",
			port:        8081,
			hours:       4,
			wantCalls:   []string{"IsCut " + testVMAddr, "Unexpose 8081", exposeCall(8081, "4h0m0s")},
			wantEntries: []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(14)}},
		},
		{
			name:      "error - VM cut",
			fw:        fakeFirewall{cut: true},
			port:      8081,
			hours:     4,
			wantErr:   expose.ErrVMCut,
			wantCalls: []string{"IsCut " + testVMAddr},
		},
		{
			name:       "error - cut check fails",
			fw:         fakeFirewall{cutErr: errFake},
			port:       8081,
			hours:      4,
			wantErr:    errFake,
			wantPrefix: "checking cut",
			wantCalls:  []string{"IsCut " + testVMAddr},
		},
		{
			name:       "error - firewall fails",
			fw:         fakeFirewall{exposeErr: errFake},
			port:       8081,
			hours:      4,
			wantErr:    errFake,
			wantPrefix: "exposing port",
			wantCalls:  []string{"IsCut " + testVMAddr, "Unexpose 8081", exposeCall(8081, "4h0m0s")},
		},
		{
			name:        "error - firewall fails on re-expose keeps other ports",
			state:       both,
			fw:          fakeFirewall{exposeErr: errFake},
			port:        8081,
			hours:       4,
			wantErr:     errFake,
			wantPrefix:  "exposing port",
			wantCalls:   []string{"IsCut " + testVMAddr, "Unexpose 8081", exposeCall(8081, "4h0m0s")},
			wantEntries: []expose.Exposure{{Port: 19000, From: testFrom, ExpiresAt: at(12)}},
		},
		{
			name:       "error - saving state fails before the firewall opens",
			missingDir: true,
			port:       8081,
			hours:      4,
			wantPrefix: "saving exposures",
			wantCalls:  []string{"IsCut " + testVMAddr, "Unexpose 8081"},
		},
		{
			name:        "happy path - re-expose extends",
			state:       []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(11)}},
			port:        8081,
			hours:       2,
			wantCalls:   []string{"IsCut " + testVMAddr, "Unexpose 8081", exposeCall(8081, "2h0m0s")},
			wantEntries: []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(12)}},
		},
		{
			name:      "happy path - second port",
			state:     []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(11)}},
			port:      19000,
			hours:     1,
			wantCalls: []string{"IsCut " + testVMAddr, "Unexpose 19000", exposeCall(19000, "1h0m0s")},
			wantEntries: []expose.Exposure{
				{Port: 8081, From: testFrom, ExpiresAt: at(11)},
				{Port: 19000, From: testFrom, ExpiresAt: at(11)},
			},
		},
		{
			name:        "happy path - prunes expired",
			state:       []expose.Exposure{{Port: 3000, From: testFrom, ExpiresAt: at(9)}},
			port:        8081,
			hours:       1,
			wantCalls:   []string{"IsCut " + testVMAddr, "Unexpose 8081", exposeCall(8081, "1h0m0s")},
			wantEntries: []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(11)}},
		},
		{
			name:        "error - unexpose before expose fails",
			state:       both,
			fw:          fakeFirewall{unexposeErr: errFake},
			port:        8081,
			hours:       4,
			wantErr:     errFake,
			wantPrefix:  "unexposing port",
			wantCalls:   []string{"IsCut " + testVMAddr, "Unexpose 8081"},
			wantEntries: both,
		},
		{name: "error - reserved port", port: 22, hours: 4, wantErr: expose.ErrReservedPort},
		{name: "error - bad hours", port: 8081, hours: 0, wantErr: expose.ErrInvalidHours},
		{name: "error - too many hours", port: 8081, hours: 9, wantErr: expose.ErrInvalidHours},
		{
			name:     "error - corrupt state",
			rawState: "version: 9\n",
			port:     8081,
			hours:    4,
			wantErr:  config.ErrUnknownVersion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "exposed.yaml")
			if tt.missingDir {
				path = filepath.Join(t.TempDir(), "missing", "exposed.yaml")
			}

			if tt.state != nil {
				writeState(t, path, tt.state...)
			}

			if tt.rawState != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.rawState), 0o644))
			}

			fw := tt.fw

			// when
			got, err := newExposer(&fw, path).Open(t.Context(), tt.port, tt.hours)

			// then
			assert.Equal(t, tt.wantCalls, fw.calls)

			if tt.wantErr != nil || tt.wantPrefix != "" {
				require.Error(t, err)

				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}

				assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())

				if tt.rawState == "" {
					assert.Equal(t, tt.wantEntries, readState(t, path))
				}

				return
			}

			require.NoError(t, err)

			want := expose.Exposure{Port: tt.port, From: testFrom, ExpiresAt: at(10 + tt.hours)}
			assert.Equal(t, want, got)
			assert.Equal(t, tt.wantEntries, readState(t, path))

			info, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(data), "version: 1"), string(data))
		})
	}
}

func TestExposer_Close(t *testing.T) {
	tests := []struct {
		name        string
		state       []expose.Exposure
		rawState    string
		fw          fakeFirewall
		port        int
		wantErr     error
		wantPrefix  string
		wantCalls   []string
		wantEntries []expose.Exposure
		wantMissing bool
	}{
		{
			name: "happy path - open port",
			state: []expose.Exposure{
				{Port: 8081, From: testFrom, ExpiresAt: at(11)},
				{Port: 19000, From: testFrom, ExpiresAt: at(12)},
			},
			port:        8081,
			wantCalls:   []string{"Unexpose 8081"},
			wantEntries: []expose.Exposure{{Port: 19000, From: testFrom, ExpiresAt: at(12)}},
		},
		{
			name:        "happy path - missing state stays missing",
			port:        8081,
			wantCalls:   []string{"Unexpose 8081"},
			wantMissing: true,
		},
		{
			name:       "error - firewall error",
			state:      []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(11)}},
			fw:         fakeFirewall{unexposeErr: errFake},
			port:       8081,
			wantErr:    errFake,
			wantPrefix: "unexposing port",
			wantCalls:  []string{"Unexpose 8081"},
		},
		{
			name:       "error - corrupt state still closes the firewall",
			rawState:   "version: 9\n",
			port:       8081,
			wantErr:    config.ErrUnknownVersion,
			wantPrefix: "loading exposures",
			wantCalls:  []string{"Unexpose 8081"},
		},
		{name: "error - bad port", port: 0, wantErr: expose.ErrInvalidPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "exposed.yaml")
			if tt.state != nil {
				writeState(t, path, tt.state...)
			}

			if tt.rawState != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.rawState), 0o644))
			}

			fw := tt.fw

			// when
			err := newExposer(&fw, path).Close(t.Context(), tt.port)

			// then
			assert.Equal(t, tt.wantCalls, fw.calls)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
			} else {
				require.NoError(t, err)
			}

			if tt.wantMissing {
				assert.NoFileExists(t, path)
				return
			}

			if tt.rawState == "" && tt.port != 0 {
				assert.Equal(t, tt.wantEntries, readState(t, path))
			}
		})
	}
}

func TestExposer_CloseAll(t *testing.T) {
	tests := []struct {
		name       string
		fw         fakeFirewall
		wantPrefix string
	}{
		{name: "happy path - clears state"},
		{
			name:       "error - firewall error still clears state",
			fw:         fakeFirewall{unexposeAll: errFake},
			wantPrefix: "unexposing all",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "exposed.yaml")
			writeState(
				t,
				path,
				expose.Exposure{Port: 8081, From: testFrom, ExpiresAt: at(11)},
				expose.Exposure{Port: 19000, From: testFrom, ExpiresAt: at(12)},
			)

			fw := tt.fw

			// when
			err := newExposer(&fw, path).CloseAll(t.Context())

			// then
			assert.Equal(t, []string{"UnexposeAll"}, fw.calls)
			assert.Empty(t, readState(t, path))

			if tt.wantPrefix == "" {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			assert.True(t, strings.HasPrefix(err.Error(), tt.wantPrefix), err.Error())
		})
	}

	t.Run("happy path - missing state stays missing", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "exposed.yaml")
		fw := fakeFirewall{}

		// when
		err := newExposer(&fw, path).CloseAll(t.Context())

		// then
		require.NoError(t, err)
		assert.NoFileExists(t, path)
	})
}

func TestList(t *testing.T) {
	tests := []struct {
		name     string
		state    []expose.Exposure
		rawState string
		missing  bool
		want     []expose.Exposure
		wantErr  error
	}{
		{name: "happy path - missing file", missing: true},
		{
			name: "happy path - drops expired",
			state: []expose.Exposure{
				{Port: 3000, From: testFrom, ExpiresAt: at(9)},
				{Port: 8081, From: testFrom, ExpiresAt: at(11)},
			},
			want: []expose.Exposure{{Port: 8081, From: testFrom, ExpiresAt: at(11)}},
		},
		{name: "error - unknown version", rawState: "version: 9\n", wantErr: config.ErrUnknownVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "exposed.yaml")
			if tt.state != nil {
				writeState(t, path, tt.state...)
			}

			if tt.rawState != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.rawState), 0o644))
			}

			// when
			got, err := expose.List(path, testNow)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
