package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vm"
)

func TestPrintVMCheckJSON(t *testing.T) {
	tests := []struct {
		name    string
		check   vm.RecipeCheck
		err     error
		want    string
		wantErr error
	}{
		{
			name:  "happy path - up to date",
			check: vm.RecipeCheck{Detail: "up to date", Recorded: true, DotclaudeChecked: true},
			want: `{"version":1,"up_to_date":true,"needs_rebuild":false,"recorded":true,` +
				`"dotclaude_checked":true,"summary":"up to date","changes":[]}`,
		},
		{
			name: "error - stale in place",
			check: vm.RecipeCheck{
				Detail:           "update in place with make vm-update: claude",
				Recorded:         true,
				DotclaudeChecked: true,
				Changes:          []vm.Change{{Part: "claude"}},
			},
			err: vm.ErrStale,
			want: `{"version":1,"up_to_date":false,"needs_rebuild":false,"recorded":true,` +
				`"dotclaude_checked":true,"summary":"update in place with make vm-update: claude",` +
				`"changes":[{"part":"claude","in_place":true}]}`,
			wantErr: vm.ErrStale,
		},
		{
			name: "error - stale needs a rebuild",
			check: vm.RecipeCheck{
				Detail:   "rebuild: image",
				Recorded: true,
				Changes:  []vm.Change{{Part: "image", Rebuild: true}},
			},
			err: vm.ErrStale,
			want: `{"version":1,"up_to_date":false,"needs_rebuild":true,"recorded":true,` +
				`"dotclaude_checked":false,"summary":"rebuild: image",` +
				`"changes":[{"part":"image","in_place":false}]}`,
			wantErr: vm.ErrStale,
		},
		{
			name:  "error - not recorded",
			check: vm.RecipeCheck{Detail: "not recorded", DotclaudeChecked: true},
			err:   vm.ErrStale,
			want: `{"version":1,"up_to_date":false,"needs_rebuild":true,"recorded":false,` +
				`"dotclaude_checked":true,"summary":"not recorded","changes":[]}`,
			wantErr: vm.ErrStale,
		},
		{
			name:    "error - check fails",
			check:   vm.RecipeCheck{Detail: "unknown"},
			err:     errFakeCheck,
			wantErr: errFakeCheck,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := printVMCheckJSON(&out, tt.check, tt.err)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			if tt.want == "" {
				assert.Empty(t, out.String())
				return
			}

			assert.Equal(t, 1, strings.Count(out.String(), "\n"))
			assert.JSONEq(t, tt.want, out.String())
		})
	}
}
