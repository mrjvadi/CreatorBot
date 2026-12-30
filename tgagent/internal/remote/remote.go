// Package remote runs tools through the tgagent daemon over NATS
// (svc.v1.tgagent.call) instead of through a local Telegram connection. It
// exposes exactly the tools the local agent has, because the tool list comes
// from the same registry.
package remote

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// CallTimeout bounds one call; the daemon's own handler budget is shorter.
const CallTimeout = 25 * time.Second

// Client calls tools on one account of the daemon.
type Client struct {
	conn    *natsx.Conn
	caller  tgagentv1.Caller
	account string
	tools   []agent.ToolInfo
}

// New builds a Client. conn must have the tgagent-client NATS identity.
func New(conn *natsx.Conn, caller tgagentv1.Caller, account string) *Client {
	reg := agent.New(agent.Config{Guard: guard.New(0)})
	return &Client{conn: conn, caller: caller, account: account, tools: reg.Tools()}
}

// Tools is the same list the local agent exposes.
func (c *Client) Tools() []agent.ToolInfo { return c.tools }

// Call runs a tool through the daemon.
func (c *Client) Call(ctx context.Context, name string, raw json.RawMessage) (any, *toolerr.Error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	rep, err := natsx.Request[tgagentv1.CallRequest, tgagentv1.CallReply](ctx, c.conn, tgagentv1.SubjCall,
		tgagentv1.CallRequest{Caller: c.caller, Account: c.account, Tool: name, Args: raw})
	if err != nil {
		return nil, convert(err)
	}
	var out map[string]any
	if json.Unmarshal(rep.Result, &out) != nil || out == nil {
		return nil, toolerr.New(toolerr.Internal, "the daemon returned an unreadable result")
	}
	return out, nil
}

func convert(err error) *toolerr.Error {
	if reason := errorsv1.Reason(err); reason != "" {
		te := &toolerr.Error{Code: reason, Message: messageOf(err)}
		var e *errorsv1.Error
		if asErr(err, &e) {
			if n, perr := strconv.Atoi(e.Details[tgagentv1.DetailRetryAfter]); perr == nil {
				te.RetryAfterSeconds = n
			}
		}
		return te
	}
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeUnavailable:
		return toolerr.New(toolerr.Unavailable, "tgagent daemon is unreachable")
	case errorsv1.CodeDeadlineExceeded:
		return toolerr.New(toolerr.Timeout, "no reply from the tgagent daemon in time; the call may or may not have been carried out")
	}
	return toolerr.New(toolerr.Internal, "tgagent daemon error")
}

func asErr(err error, target **errorsv1.Error) bool {
	e, ok := err.(*errorsv1.Error)
	if ok {
		*target = e
	}
	return ok
}

func messageOf(err error) string {
	if e, ok := err.(*errorsv1.Error); ok {
		return e.Message
	}
	return "request refused"
}
