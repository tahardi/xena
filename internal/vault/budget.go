package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	budgetDirMode  = 0o700
	budgetFileMode = 0o600
)

var errBudgetSpent = errors.New("daily write budget spent")

type budgetState struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
}

type Budget struct {
	Path  string
	Limit int64
}

func (b *Budget) Charge(size int, now time.Time) error {
	if b.Limit <= 0 {
		return nil
	}

	day := now.Format(time.DateOnly)
	used, err := b.used(day)
	if err != nil {
		return err
	}

	total := used + int64(size)
	if total > b.Limit {
		return fmt.Errorf("charging the daily write budget: %w", errBudgetSpent)
	}

	return b.record(day, total)
}

func (b *Budget) used(day string) (int64, error) {
	raw, err := os.ReadFile(b.Path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("reading the daily write budget: %w", err)
	}

	var state budgetState
	if json.Unmarshal(raw, &state) != nil || state.Day != day {
		return 0, nil
	}
	return state.Bytes, nil
}

func (b *Budget) record(day string, total int64) error {
	if err := os.MkdirAll(filepath.Dir(b.Path), budgetDirMode); err != nil {
		return fmt.Errorf("creating the budget folder: %w", err)
	}

	raw, err := json.Marshal(budgetState{Day: day, Bytes: total})
	if err != nil {
		return fmt.Errorf("recording the daily write budget: %w", err)
	}

	// ponytail: plain write of about forty bytes, so a torn file loses the day's total; temp file and rename if it matters
	if err := os.WriteFile(b.Path, raw, budgetFileMode); err != nil {
		return fmt.Errorf("recording the daily write budget: %w", err)
	}
	return nil
}
