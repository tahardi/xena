package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

var (
	ErrIncompleteJiraSecret = errors.New("jira secret is missing JIRA_EMAIL or JIRA_TOKEN")
	ErrJiraUnreachable      = errors.New("jira site unreachable")
)

func JiraStatus(ctx context.Context, c *http.Client, secret []byte) (int, error) {
	env := parseEnv(string(secret))
	if !strings.HasPrefix(env["JIRA_SITE"], "https://") {
		return 0, fmt.Errorf("checking jira site: %w", ErrInsecureSite)
	}

	if env["JIRA_EMAIL"] == "" || env[jiraTokenKey] == "" {
		return 0, fmt.Errorf("checking jira secret: %w", ErrIncompleteJiraSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env["JIRA_SITE"]+"/rest/api/3/myself", nil)
	if err != nil {
		return 0, fmt.Errorf("building jira request: %w", err)
	}

	req.SetBasicAuth(env["JIRA_EMAIL"], env[jiraTokenKey])

	resp, err := c.Do(req)
	if err != nil {
		return 0, fmt.Errorf("checking jira token: %w: %w", ErrJiraUnreachable, err)
	}

	_ = resp.Body.Close()

	return resp.StatusCode, nil
}
