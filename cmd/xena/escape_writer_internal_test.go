package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEscapeWriter_Write(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "happy path - plain text",
			input: "Desktop name: dev\n",
			want:  "Desktop name: dev\n",
		},
		{
			name:  "happy path - escape sequence",
			input: "Desktop name: \x1b]0;owned\x07\n",
			want:  "Desktop name: \\x1b]0;owned\\x07\n",
		},
		{
			name:  "happy path - direction override",
			input: "name \u202edev",
			want:  "name \\u202edev",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			var out bytes.Buffer
			writer := escapeWriter{w: &out}

			// when
			n, err := writer.Write([]byte(tc.input))

			// then
			require.NoError(t, err)
			require.Equal(t, len(tc.input), n)
			require.Equal(t, tc.want, out.String())
		})
	}
}
