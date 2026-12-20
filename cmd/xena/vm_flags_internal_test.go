package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVMFlags(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantRest []string
		wantYes  bool
		wantJSON bool
	}{
		{name: "happy path - no flags", args: []string{"update"}, wantRest: []string{"update"}},
		{
			name:     "happy path - yes after the subcommand",
			args:     []string{"rebuild", "--yes"},
			wantRest: []string{"rebuild"},
			wantYes:  true,
		},
		{
			name:     "happy path - yes after a snapshot name",
			args:     []string{"snapshot", "pre", "--yes"},
			wantRest: []string{"snapshot", "pre"},
			wantYes:  true,
		},
		{
			name:     "happy path - json and yes",
			args:     []string{"check", "--json", "--yes"},
			wantRest: []string{"check"},
			wantYes:  true,
			wantJSON: true,
		},
		{
			name:     "happy path - other dashes stay",
			args:     []string{"provision", "--force"},
			wantRest: []string{"provision", "--force"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			original := append([]string(nil), tt.args...)

			// when
			rest, yes, asJSON := vmFlags(tt.args)

			// then
			assert.Equal(t, tt.wantRest, rest)
			assert.Equal(t, tt.wantYes, yes)
			assert.Equal(t, tt.wantJSON, asJSON)
			assert.Equal(t, original, tt.args)
		})
	}
}
