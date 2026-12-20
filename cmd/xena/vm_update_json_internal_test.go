package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/tahardi/xena/internal/vm"
)

var errFakeInstall = errors.New("install\x1b[31m failed")

func TestNewVMUpdateJSON(t *testing.T) {
	tests := []struct {
		name   string
		output string
		err    error
		want   vmUpdateJSON
	}{
		{
			name:   "happy path - updated",
			output: "writing files\nreloading services\nvm updated\n",
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "done",
				Output:  []string{"writing files", "reloading services", "vm updated"},
			},
		},
		{
			name:   "happy path - control codes in the output are escaped",
			output: "cloning x: exit 128: fatal\x1b[31m\n",
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "done",
				Output:  []string{`cloning x: exit 128: fatal\x1b[31m`},
			},
		},
		{
			name:   "happy path - up to date",
			output: "vm already up to date\n",
			want:   vmUpdateJSON{Version: 1, Outcome: "done", Output: []string{"vm already up to date"}},
		},
		{
			name: "happy path - no output",
			want: vmUpdateJSON{Version: 1, Outcome: "done", Output: []string{}},
		},
		{
			name:   "error - rebuild needed",
			output: "rebuild: image\n",
			err:    fmt.Errorf("updating vm: %w", vm.ErrRebuildNeeded),
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "rebuild_needed",
				Output:  []string{"rebuild: image"},
				Error:   "updating vm: vm needs a rebuild",
			},
		},
		{
			name:   "error - no vm",
			output: "no vm to update\n",
			err:    fmt.Errorf("updating vm: %w", vm.ErrUndefined),
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "no_vm",
				Output:  []string{"no vm to update"},
				Error:   "updating vm: vm is not defined",
			},
		},
		{
			name: "error - not running",
			err:  fmt.Errorf("updating vm: %w", vm.ErrNotRunning),
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "not_running",
				Output:  []string{},
				Error:   "updating vm: vm is not running",
			},
		},
		{
			name: "error - cut",
			err:  fmt.Errorf("updating vm: %w", vm.ErrCut),
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "cut",
				Output:  []string{},
				Error:   "updating vm: vm network is cut",
			},
		},
		{
			name:   "error - other failure",
			output: "writing files\n",
			err:    fmt.Errorf("updating vm: %w", errFakeInstall),
			want: vmUpdateJSON{
				Version: 1,
				Outcome: "failed",
				Output:  []string{"writing files"},
				Error:   `updating vm: install\x1b[31m failed`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			output := tt.output

			// when
			got := newVMUpdateJSON(output, tt.err)

			// then
			assert.Equal(t, tt.want, got)
		})
	}
}
