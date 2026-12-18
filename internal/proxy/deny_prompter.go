package proxy

import (
	"context"
	"net/netip"
)

type DenyPrompter struct{}

func (DenyPrompter) Ask(_ context.Context, _ netip.Addr, _ string, _ int) (Answer, error) {
	return AnswerDeny, nil
}
