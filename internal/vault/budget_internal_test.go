package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const testLimit = 1000

func TestBudget_Charge(t *testing.T) {
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		limit      int64
		state      string
		writeState bool
		size       int
		wantDay    string
		wantBytes  int64
		wantNoFile bool
		wantErr    error
	}{
		{
			name:      "happy path - first charge records the day",
			limit:     testLimit,
			size:      100,
			wantDay:   "2026-11-17",
			wantBytes: 100,
		},
		{
			name:       "happy path - adds to the same day",
			limit:      testLimit,
			state:      `{"day":"2026-11-17","bytes":100}`,
			writeState: true,
			size:       50,
			wantDay:    "2026-11-17",
			wantBytes:  150,
		},
		{
			name:       "happy path - a new local day starts over",
			limit:      testLimit,
			state:      `{"day":"2026-11-16","bytes":1000}`,
			writeState: true,
			size:       50,
			wantDay:    "2026-11-17",
			wantBytes:  50,
		},
		{
			name:       "happy path - a charge up to the limit is allowed",
			limit:      testLimit,
			state:      `{"day":"2026-11-17","bytes":950}`,
			writeState: true,
			size:       50,
			wantDay:    "2026-11-17",
			wantBytes:  testLimit,
		},
		{
			name:       "happy path - unreadable state starts the day over",
			limit:      testLimit,
			state:      "not json",
			writeState: true,
			size:       50,
			wantDay:    "2026-11-17",
			wantBytes:  50,
		},
		{
			name:       "happy path - no limit records nothing",
			size:       100,
			wantNoFile: true,
		},
		{
			name:       "error - over the budget",
			limit:      testLimit,
			state:      `{"day":"2026-11-17","bytes":990}`,
			writeState: true,
			size:       11,
			wantDay:    "2026-11-17",
			wantBytes:  990,
			wantErr:    errBudgetSpent,
		},
		{
			name:       "error - over the budget on its own",
			limit:      testLimit,
			size:       testLimit + 1,
			wantNoFile: true,
			wantErr:    errBudgetSpent,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "vault-budget.json")
			if tt.writeState {
				require.NoError(t, os.WriteFile(path, []byte(tt.state), 0o600))
			}

			budget := &Budget{Path: path, Limit: tt.limit}

			// when
			err := budget.Charge(tt.size, now)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if tt.wantNoFile {
				require.NoFileExists(t, path)
				return
			}

			raw, err := os.ReadFile(path)
			require.NoError(t, err)

			var got budgetState
			require.NoError(t, json.Unmarshal(raw, &got))
			require.Equal(t, budgetState{Day: tt.wantDay, Bytes: tt.wantBytes}, got)
		})
	}

	t.Run("error - unwritable folder", func(t *testing.T) {
		// given
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		budget := &Budget{Path: filepath.Join(dir, "vault-budget.json"), Limit: testLimit}

		// when
		err := budget.Charge(1, now)

		// then
		require.ErrorContains(t, err, "recording the daily write budget")
	})

	t.Run("error - budget folder cannot be made", func(t *testing.T) {
		// given
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		budget := &Budget{Path: filepath.Join(dir, "state", "vault-budget.json"), Limit: testLimit}

		// when
		err := budget.Charge(1, now)

		// then
		require.ErrorContains(t, err, "creating the budget folder")
	})

	t.Run("error - budget file cannot be read", func(t *testing.T) {
		// given
		path := filepath.Join(t.TempDir(), "vault-budget.json")
		require.NoError(t, os.Mkdir(path, 0o700))

		budget := &Budget{Path: path, Limit: testLimit}

		// when
		err := budget.Charge(1, now)

		// then
		require.ErrorContains(t, err, "reading the daily write budget")
	})
}
