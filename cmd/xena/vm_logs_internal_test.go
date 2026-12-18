package main

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/vm"
)

var (
	errFakeState = errors.New("virsh failed")
	errFakeLog   = errors.New("agent failed")
)

type fakeVMLogReader struct {
	state    string
	stateErr error
	lines    []string
	logErr   error
}

func (f *fakeVMLogReader) State(_ context.Context) (string, error) {
	return f.state, f.stateErr
}

func (f *fakeVMLogReader) CloudInitLog(_ context.Context) ([]string, error) {
	return f.lines, f.logErr
}

func TestPrintVMLogs(t *testing.T) {
	tests := []struct {
		name          string
		reader        *fakeVMLogReader
		want          string
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:   "happy path - prints each line",
			reader: &fakeVMLogReader{state: vm.StateRunning, lines: []string{"a", "b"}},
			want:   "a\nb\n",
		},
		{
			name:   "happy path - escapes control characters",
			reader: &fakeVMLogReader{state: vm.StateRunning, lines: []string{"x\x1b[2Jy"}},
			want:   "x\\x1b[2Jy\n",
		},
		{
			name:          "error - vm not running",
			reader:        &fakeVMLogReader{state: "shut off"},
			wantErr:       vm.ErrNotRunning,
			wantErrPrefix: "reading first-boot log: ",
		},
		{
			name:          "error - state fails",
			reader:        &fakeVMLogReader{stateErr: errFakeState},
			wantErr:       errFakeState,
			wantErrPrefix: "reading first-boot log: ",
		},
		{
			name:    "error - log read fails",
			reader:  &fakeVMLogReader{state: vm.StateRunning, logErr: errFakeLog},
			wantErr: errFakeLog,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := printVMLogs(context.Background(), tt.reader, &out)

			// then
			requireCmdErr(t, err, tt.wantErr, tt.wantErrPrefix)
			require.Equal(t, tt.want, out.String())
			require.NotContains(t, out.String(), "\x1b")
		})
	}
}
