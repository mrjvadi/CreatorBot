package search

import (
	"context"
	"encoding/json"
	"time"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const callTimeout = 12 * time.Second

// Bus calls tgagent over NATS as the emoji search caller.
type Bus struct {
	Conn *natsx.Conn
	Key  string // the caller key of tgagentv1.CallerEmojiSearch
}

// Call implements Agent. The account is left to the daemon.
func (b Bus) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	rep, err := natsx.Request[tgagentv1.CallRequest, tgagentv1.CallReply](ctx, b.Conn, tgagentv1.SubjCall,
		tgagentv1.CallRequest{Caller: tgagentv1.Caller{ServiceID: tgagentv1.CallerEmojiSearch, ServiceKey: b.Key}, Tool: tool, Args: raw})
	if err != nil {
		return nil, err
	}
	return rep.Result, nil
}
