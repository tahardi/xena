package inventory

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

func JiraStatus(ctx context.Context, c *http.Client, secret []byte) (int, error) {
	env := parseEnv(string(secret))
	if !strings.HasPrefix(env["JIRA_SITE"], "https://") {
		return 0, fmt.Errorf("checking jira site: %w", ErrInsecureSite)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env["JIRA_SITE"]+"/rest/api/3/myself", nil)
	if err != nil {
		return 0, fmt.Errorf("building jira request: %w", err)
	}
	req.SetBasicAuth(env["JIRA_EMAIL"], env[jiraTokenKey])

	resp, err := c.Do(req)
	if err != nil {
		return 0, fmt.Errorf("checking jira token: %w", err)
	}
	_ = resp.Body.Close()

	return resp.StatusCode, nil
}
