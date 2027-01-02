package github

import (
	"context"
	"fmt"
	"net/http"
)

func TokenAccepted(ctx context.Context, api, token string, c *http.Client) (bool, error) {
	resp, err := send(ctx, c, http.MethodGet, api+"/installation/repositories", token, nil)
	if err != nil {
		return false, fmt.Errorf("checking token: %w", err)
	}

	defer closeBody(resp)

	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return false, nil
	default:
		return false, fmt.Errorf("checking token: %w: %d", ErrUnexpectedStatus, resp.StatusCode)
	}
}
