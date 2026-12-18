package main

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vm"
)

var errFakeWrite = errors.New("disk full")

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errFakeWrite
}

func TestWriteBuildTimes(t *testing.T) {
	phases := []vm.Phase{
		{Name: "base image", Took: 300 * time.Millisecond},
		{Name: "prepared image", Took: 5*time.Minute + 2600*time.Millisecond},
		{Name: "provision", Took: 6 * time.Minute},
	}
	total := 12*time.Minute + 4400*time.Millisecond

	tests := []struct {
		name    string
		writer  func() (io.Writer, *bytes.Buffer)
		want    string
		wantErr error
	}{
		{
			name: "happy path - lists each phase rounded to the second",
			writer: func() (io.Writer, *bytes.Buffer) {
				var out bytes.Buffer
				return &out, &out
			},
			want: "vm ready in 12m4s\n  base image      0s\n  prepared image  5m3s\n  provision       6m0s\n",
		},
		{
			name: "error - write fails",
			writer: func() (io.Writer, *bytes.Buffer) {
				return failingWriter{}, nil
			},
			wantErr: errFakeWrite,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			w, out := tt.writer()

			// when
			err := writeBuildTimes(w, total, phases)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, "printing build times: ")
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, out.String())
		})
	}
}
