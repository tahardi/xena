package vmexec

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCappedWriter_Write(t *testing.T) {
	tests := []struct {
		name       string
		limit      int64
		writes     []int
		wantN      []int
		wantStored int
		wantErrAt  int
	}{
		{
			name:       "happy path - under the limit",
			limit:      16,
			writes:     []int{4, 4},
			wantN:      []int{4, 4},
			wantStored: 8,
		},
		{
			name:       "happy path - exactly the limit",
			limit:      8,
			writes:     []int{4, 4},
			wantN:      []int{4, 4},
			wantStored: 8,
		},
		{
			name:       "error - one write over the limit",
			limit:      8,
			writes:     []int{9},
			wantN:      []int{0},
			wantStored: 0,
			wantErrAt:  1,
		},
		{
			name:       "error - a later write crosses the limit",
			limit:      8,
			writes:     []int{8, 1},
			wantN:      []int{8, 0},
			wantStored: 8,
			wantErrAt:  2,
		},
		{
			name:       "happy path - empty write at the limit",
			limit:      0,
			writes:     []int{0},
			wantN:      []int{0},
			wantStored: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			capped := &cappedWriter{left: tt.limit}

			for i, size := range tt.writes {
				// when
				p := bytes.Repeat([]byte("x"), size)
				n, err := capped.Write(p)
				clear(p)

				// then
				require.Equal(t, tt.wantN[i], n)
				require.LessOrEqual(t, int64(len(capped.Bytes())), tt.limit)

				if i+1 == tt.wantErrAt {
					require.ErrorIs(t, err, ErrReplyTooLarge)
					continue
				}

				require.NoError(t, err)
			}

			require.Equal(t, strings.Repeat("x", tt.wantStored), string(capped.Bytes()))
			require.Equal(t, tt.wantErrAt != 0, capped.exceeded)
		})
	}
}
