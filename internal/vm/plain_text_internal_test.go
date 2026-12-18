package vm

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlainText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "happy path - plain line", in: "Setting up git", want: "Setting up git"},
		{
			name: "happy path - strips colors",
			in:   "\x1b[101m\x1b[97m[ERROR]\x1b[49m\x1b[39m Alternatively iptables checks can be disabled",
			want: "[ERROR] Alternatively iptables checks can be disabled",
		},
		{name: "happy path - strips cursor moves", in: "\x1b[2K\x1b[1Gdone\x1b[?25h", want: "done"},
		{name: "happy path - strips other escapes", in: "\x1b7saved\x1b8", want: "saved"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// when
			got := plainText(tt.in)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}
