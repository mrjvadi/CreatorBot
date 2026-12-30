package botkit

import (
	"sort"
	"strings"
)

// Handler handles one update. A returned error is logged under a correlation
// id and the user sees a generic message; ErrExpired gets the polite "start
// over" text. Telegram redelivers, so handlers must be safe to run twice:
// anything that moves money goes through a single-use token or Take.
type Handler func(*Ctx) error

// StepHandler handles a private message from a user who is in the middle of a
// flow (state exists). It receives the flow as stored.
type StepHandler func(*Ctx, Flow) error

type cbRoute struct {
	prefix string
	h      Handler
}

// Router maps updates to handlers. Build it before Run; it is read-only after.
type Router struct {
	cmds       map[string]Handler
	cbs        []cbRoute // longest prefix first
	text       Handler
	step       StepHandler
	chatTypes  map[string]bool
	keepOnCmd  bool
	unknownCmd Handler
	guard      func(c *Ctx, route string) (handled bool, err error)
}

// Guard runs before the handler of every route. handled true means the update
// is done with (the guard answered it). A route is named as in Routes, and a
// step by its flow: "step:<flow>".
func (r *Router) Guard(g func(c *Ctx, route string) (handled bool, err error)) *Router {
	r.guard = g
	return r
}

// Routes names every registered handler: "cmd:<name>", "cb:<prefix>", "text",
// "step" and "cmd:*" (the unknown-command handler). Steps are told apart only
// by their flow, which the bot lists itself.
func (r *Router) Routes() []string {
	var out []string
	for name := range r.cmds {
		out = append(out, "cmd:"+name)
	}
	for _, c := range r.cbs {
		out = append(out, "cb:"+c.prefix)
	}
	if r.text != nil {
		out = append(out, "text")
	}
	if r.step != nil {
		out = append(out, "step")
	}
	if r.unknownCmd != nil {
		out = append(out, "cmd:*")
	}
	sort.Strings(out)
	return out
}

// NewRouter returns a router that serves private chats only.
func NewRouter() *Router {
	return &Router{cmds: map[string]Handler{}, chatTypes: map[string]bool{"private": true}}
}

// Command registers /name (no slash, case-insensitive). The text after the
// command is Ctx.Args. "/name@thisbot" matches; "/name@otherbot" does not.
func (r *Router) Command(name string, h Handler) *Router {
	r.cmds[strings.ToLower(strings.TrimPrefix(name, "/"))] = h
	return r
}

// Callback registers a handler for callback_data starting with prefix (for
// example "menu:"). Ctx.Data is what follows the prefix. The longest matching
// prefix wins.
func (r *Router) Callback(prefix string, h Handler) *Router {
	r.cbs = append(r.cbs, cbRoute{prefix, h})
	sort.SliceStable(r.cbs, func(i, j int) bool { return len(r.cbs[i].prefix) > len(r.cbs[j].prefix) })
	return r
}

// Text registers the handler for plain text that is not a command and arrives
// when the user is not in a flow.
func (r *Router) Text(h Handler) *Router { r.text = h; return r }

// Step registers the conversation step handler: any non-command private
// message from a user who has a stored flow goes here instead of Text. Needs
// Config.States.
func (r *Router) Step(h StepHandler) *Router { r.step = h; return r }

// UnknownCommand registers the handler for commands nobody registered.
func (r *Router) UnknownCommand(h Handler) *Router { r.unknownCmd = h; return r }

// KeepFlowOnCommand stops a command from clearing the user's flow. By default
// any command abandons the flow, so /start is always a way out.
func (r *Router) KeepFlowOnCommand() *Router { r.keepOnCmd = true; return r }

// AllowChatTypes replaces the default (private only) set of chat types served:
// "private", "group", "supergroup", "channel". Everything else is ignored.
func (r *Router) AllowChatTypes(types ...string) *Router {
	r.chatTypes = map[string]bool{}
	for _, t := range types {
		r.chatTypes[t] = true
	}
	return r
}

func (r *Router) allowed(chatType string) bool { return r.chatTypes[chatType] }

func (r *Router) callback(data string) (Handler, string, string) {
	for _, c := range r.cbs {
		if strings.HasPrefix(data, c.prefix) {
			return c.h, data[len(c.prefix):], "cb:" + c.prefix
		}
	}
	return nil, "", ""
}

// parseCommand splits "/cmd@bot args". cmd is "" when text is not a command or
// is addressed to a different bot (bot is this bot's username; "" skips the
// check).
func parseCommand(text, bot string) (cmd, args string) {
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	head, rest := text[1:], ""
	if i := strings.IndexAny(head, " \t\n"); i >= 0 {
		head, rest = head[:i], strings.TrimSpace(head[i+1:])
	}
	if at := strings.IndexByte(head, '@'); at >= 0 {
		if bot != "" && !strings.EqualFold(head[at+1:], bot) {
			return "", ""
		}
		head = head[:at]
	}
	if head == "" {
		return "", ""
	}
	return strings.ToLower(head), rest
}
