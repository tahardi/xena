package main

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/kill"
)

func TestJiraBot(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		want    kill.JiraBot
		wantErr error
	}{
		{
			name: "happy path - full env file",
			env:  "JIRA_SITE=https://example.atlassian.net\nJIRA_EMAIL=bot@example.com\nJIRA_TOKEN=test-token\n",
			want: kill.JiraBot{Site: "https://example.atlassian.net", Email: "bot@example.com", Token: "test-token"},
		},
		{
			name:    "error - token missing",
			env:     "JIRA_SITE=https://example.atlassian.net\nJIRA_EMAIL=bot@example.com\n",
			wantErr: errMissingJira,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// given
			env := []byte(tc.env)

			// when
			got, err := jiraBot(env)

			// then
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRunKill(t *testing.T) {
	// given
	args := []string{"--verify", "extra"}

	// when
	err := runKill(context.Background(), args, io.Discard)

	// then
	require.ErrorIs(t, err, errKillUsage)
}
