package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errFakeRead = errors.New("reading stdin")

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errFakeRead
}

func TestConsent(t *testing.T) {
	tests := []struct {
		name          string
		sub           string
		in            io.Reader
		yes           bool
		wantFirstLine string
		wantContains  []string
		wantEmpty     bool
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:          "happy path - rebuild answered yes",
			sub:           "rebuild",
			in:            strings.NewReader("y\n"),
			wantFirstLine: "xena vm rebuild will:",
			wantContains:  []string{"stop and destroy the vm, its disk, and all its snapshots", "touch your YubiKey"},
		},
		{
			name:          "happy path - update names the Maple config",
			sub:           "update",
			in:            strings.NewReader("y\n"),
			wantFirstLine: "xena vm update will:",
			wantContains:  []string{"copy the desktop's Maple config into the vm"},
		},
		{
			name:          "happy path - yes without a newline",
			sub:           "rebuild",
			in:            strings.NewReader("y"),
			wantFirstLine: "xena vm rebuild will:",
		},
		{
			name:          "happy path - yes with spaces",
			sub:           "rebuild",
			in:            strings.NewReader(" y \n"),
			wantFirstLine: "xena vm rebuild will:",
		},
		{
			name:          "happy path - scratch build answered yes",
			sub:           "scratch build",
			in:            strings.NewReader("y\n"),
			wantFirstLine: "xena vm scratch build will:",
			wantContains:  []string{"replace the scratch vm and its unencrypted disk"},
		},
		{
			name:          "happy path - scratch destroy answered yes",
			sub:           "scratch destroy",
			in:            strings.NewReader("y\n"),
			wantFirstLine: "xena vm scratch destroy will:",
			wantContains:  []string{"remove the scratch vm"},
		},
		{
			name:          "happy path - up answered yes",
			sub:           "up",
			in:            strings.NewReader("y\n"),
			wantFirstLine: "xena vm up will:",
			wantContains: []string{
				"start the vm if it is off, resume it if it is paused, and nothing at all if it is already running",
				"only when the vm has to start",
			},
		},
		{
			name:          "happy path - yes prints the steps without reading",
			sub:           "update",
			in:            strings.NewReader(""),
			yes:           true,
			wantFirstLine: "xena vm update will:",
			wantContains:  []string{"write this checkout's vm setup files", "copy the desktop's Maple config"},
		},
		{name: "error - up answered no", sub: "up", in: strings.NewReader("n\n"), wantErr: errDeclined},
		{name: "error - up answered empty", sub: "up", in: strings.NewReader("\n"), wantErr: errDeclined},
		{name: "happy path - check prints nothing", sub: "check", in: strings.NewReader(""), wantEmpty: true},
		{name: "happy path - logs prints nothing", sub: "logs", in: strings.NewReader(""), wantEmpty: true},
		{name: "error - rebuild answered no", sub: "rebuild", in: strings.NewReader("n\n"), wantErr: errDeclined},
		{name: "error - rebuild answered empty", sub: "rebuild", in: strings.NewReader("\n"), wantErr: errDeclined},
		{
			name:          "error - reader fails",
			sub:           "rebuild",
			in:            failingReader{},
			wantErr:       errFakeRead,
			wantErrPrefix: "reading your answer: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := consent(&out, tt.in, tt.sub, tt.yes)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				if tt.wantErrPrefix != "" {
					require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
				}
				return
			}

			require.NoError(t, err)
			if tt.wantEmpty {
				assert.Empty(t, out.String())
				return
			}

			assert.Equal(t, tt.wantFirstLine, strings.SplitN(out.String(), "\n", 2)[0])
			for _, want := range tt.wantContains {
				assert.Contains(t, out.String(), want)
			}
		})
	}

	asking := []string{
		"build",
		"rebuild",
		"provision",
		"start",
		"up",
		"stop",
		"destroy",
		"snapshot",
		"restore",
		"update",
		"instructions",
	}
	for _, sub := range asking {
		t.Run("happy path - lists "+sub, func(t *testing.T) {
			// given
			var out bytes.Buffer

			// when
			err := consent(&out, strings.NewReader("y\n"), sub, false)

			// then
			require.NoError(t, err)

			lines := strings.Split(out.String(), "\n")
			assert.Equal(t, "xena vm "+sub+" will:", lines[0])
			assert.Greater(t, len(lines), 2)
			assert.Equal(t, "type y to continue: ", lines[len(lines)-1])
		})
	}
}
