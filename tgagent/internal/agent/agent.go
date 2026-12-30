package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// SelfInfo is the logged-in account (never includes the phone number).
type SelfInfo struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Premium   bool   `json:"premium,omitempty"`
}

// Config wires an Agent.
type Config struct {
	RPC    RPC
	Self   SelfInfo
	Policy policy.Policy
	// PolicyFn, when set, is consulted on every call instead of Policy, so
	// edits made while the account stays connected apply at once.
	PolicyFn   func() policy.Policy
	Home       home.Home
	Guard      *guard.Guard
	Recipients *guard.Recipients
	Audit      *audit.Logger

	// PollInterval between history polls in wait_for_message (default 2s).
	PollInterval time.Duration
	// MaxDownload caps download_media / send_file size in bytes (default 50 MiB).
	MaxDownload int64
}

// Agent runs tools. All Telegram access goes through RPC.
type Agent struct {
	cfg Config
	R   *Resolver

	writeMu sync.Mutex
	tools   map[string]*toolDef
}

// ToolInfo describes a tool for registries (MCP, CLI listing).
type ToolInfo struct {
	Name        string
	Description string
	Schema      any
	Write       bool
}

type toolDef struct {
	name, desc string
	write      bool
	untrusted  bool
	schema     any
	run        func(ctx context.Context, a *Agent, raw json.RawMessage) (any, error)
}

func def[In any](name, desc string, write, untrusted bool, fn func(ctx context.Context, a *Agent, in In) (any, error)) *toolDef {
	sch, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("schema for %s: %v", name, err))
	}
	return &toolDef{name: name, desc: desc, write: write, untrusted: untrusted, schema: sch,
		run: func(ctx context.Context, a *Agent, raw json.RawMessage) (any, error) {
			var in In
			if len(bytes.TrimSpace(raw)) == 0 {
				raw = json.RawMessage(`{}`)
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				return nil, toolerr.New(toolerr.InvalidInput, "bad arguments: %v", err)
			}
			if _, err := dec.Token(); err != io.EOF {
				return nil, toolerr.New(toolerr.InvalidInput, "bad arguments: trailing data")
			}
			return fn(ctx, a, in)
		}}
}

// New builds the Agent and registers all tools.
func New(cfg Config) *Agent {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.MaxDownload <= 0 {
		cfg.MaxDownload = 50 << 20
	}
	a := &Agent{cfg: cfg, R: NewResolver(cfg.RPC, cfg.Self.ID), tools: map[string]*toolDef{}}
	for _, d := range allTools() {
		a.tools[d.name] = d
	}
	return a
}

func (a *Agent) policy() policy.Policy {
	if a.cfg.PolicyFn != nil {
		return a.cfg.PolicyFn()
	}
	return a.cfg.Policy
}

type callerKey2 struct{}

// WithCaller records the calling service id in ctx for the audit log.
func WithCaller(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, callerKey2{}, id)
}

// HasTool reports whether name is a registered tool.
func HasTool(name string) bool {
	for _, d := range allTools() {
		if d.name == name {
			return true
		}
	}
	return false
}

// Tools lists the registered tools sorted by name.
func (a *Agent) Tools() []ToolInfo {
	var out []ToolInfo
	for _, d := range a.tools {
		out = append(out, ToolInfo{Name: d.name, Description: d.desc, Schema: d.schema, Write: d.write})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type callInfo struct {
	mu    sync.Mutex
	peer  string
	msgID int
}

type callKey struct{}

func (a *Agent) note(ctx context.Context, peer string, msgID int) {
	ci, _ := ctx.Value(callKey{}).(*callInfo)
	if ci == nil {
		return
	}
	ci.mu.Lock()
	defer ci.mu.Unlock()
	if peer != "" {
		ci.peer = peer
	}
	if msgID != 0 {
		ci.msgID = msgID
	}
}

// Call runs one tool: rate limit, panic safety, write serialization, audit.
// The returned value is JSON-ready; the error is always structured.
func (a *Agent) Call(ctx context.Context, name string, raw json.RawMessage) (out any, terr *toolerr.Error) {
	start := time.Now()
	ci := &callInfo{}
	ctx = context.WithValue(ctx, callKey{}, ci)
	d := a.tools[name]
	defer func() {
		if r := recover(); r != nil {
			out, terr = nil, toolerr.New(toolerr.Internal, "internal error")
		}
		if d == nil {
			return
		}
		outcome := "ok"
		if terr != nil {
			outcome = "error:" + terr.Code
		}
		ci.mu.Lock()
		_ = a.cfg.Audit.Log(audit.Entry{Time: start.UTC(), Tool: name, Peer: ci.peer, MessageID: ci.msgID,
			Caller: callerOf(ctx), Outcome: outcome, DurationMS: time.Since(start).Milliseconds()})
		ci.mu.Unlock()
	}()
	if d == nil {
		return nil, toolerr.New(toolerr.InvalidInput, "unknown tool %q", name)
	}
	class := guard.Read
	if d.write {
		class = guard.Write
	}
	if err := a.cfg.Guard.Acquire(ctx, name, class); err != nil {
		return nil, toolerr.As(wrapCtx(err))
	}
	if d.write {
		a.writeMu.Lock()
		defer a.writeMu.Unlock()
	}
	res, err := d.run(ctx, a, raw)
	if err != nil {
		return nil, toolerr.As(mapRPCError(err, "target"))
	}
	return finalize(res, d.untrusted)
}

func wrapCtx(err error) error {
	if _, ok := err.(*toolerr.Error); ok {
		return err
	}
	return mapRPCError(err, "call")
}

// finalize turns a result into a JSON object, stamping untrusted: true on
// anything that carries Telegram-controlled content.
func finalize(res any, untrusted bool) (any, *toolerr.Error) {
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, toolerr.New(toolerr.Internal, "internal error")
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		m = map[string]any{"result": json.RawMessage(raw)}
	}
	if untrusted {
		m["untrusted"] = true
	}
	return m, nil
}

func callerOf(ctx context.Context) string {
	s, _ := ctx.Value(callerKey2{}).(string)
	return s
}
