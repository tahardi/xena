package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func requireCmdErr(t *testing.T, err, wantErr error, wantPrefix string) {
	t.Helper()

	if wantErr == nil && wantPrefix == "" {
		require.NoError(t, err)
		return
	}

	require.Error(t, err)
	if wantErr != nil {
		require.ErrorIs(t, err, wantErr)
	}
	if wantPrefix != "" {
		require.True(t, strings.HasPrefix(err.Error(), wantPrefix), err.Error())
	}
}
