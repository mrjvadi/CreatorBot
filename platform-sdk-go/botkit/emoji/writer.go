package emoji

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Permission is what is known about whether this bot's owner may use custom
// emoji.
type Permission int

// Unknown: only text is changed. Allowed: buttons too. Denied: nothing, for a
// while.
const (
	Unknown Permission = iota
	Allowed
	Denied
)

const (
	// retryAfter is how long a refusal is believed (the owner may buy Premium).
	retryAfter = 6 * time.Hour
	// trustFor is how long buttons lose their plain emoji after the last text
	// that proved the permission (Premium may end).
	trustFor = 6 * time.Hour
	// maxChats bounds the remembered chat types.
	maxChats = 10000
)

// Writer puts the pack into one bot's messages. It is safe for concurrent use.
type Writer struct {
	marks map[rune]mark
	// Enabled is the bot's switch; nil means on.
	Enabled func(context.Context) bool
	// Log may be nil.
	Log *slog.Logger
	now func() time.Time

	mu    sync.Mutex
	state Permission
	since time.Time
	chats map[int64]string // the type of group and channel ids seen
}

// NewWriter builds a Writer of a pack.
func NewWriter(p Pack) *Writer {
	return &Writer{marks: p.marks(), now: time.Now, chats: map[int64]string{}}
}

// Permission is the state now.
func (w *Writer) Permission() Permission {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.state == Denied && w.now().Sub(w.since) >= retryAfter,
		w.state == Allowed && w.now().Sub(w.since) >= trustFor:
		w.state = Unknown
	}
	return w.state
}

func (w *Writer) set(state Permission) {
	w.mu.Lock()
	changed := w.state != state
	w.state, w.since = state, w.now()
	w.mu.Unlock()
	if changed && w.Log != nil {
		w.Log.Info("custom emoji", "allowed", state == Allowed)
	}
}

type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type sent struct {
	Chat            chat               `json:"chat"`
	Entities        []tg.MessageEntity `json:"entities"`
	CaptionEntities []tg.MessageEntity `json:"caption_entities"`
	// RichMessage stands in for the entities of a rich answer.
	RichMessage any `json:"rich_message"`
}

// showsOne reports whether a rich message holds one of the custom emoji added.
func showsOne(node any, added map[string]bool) bool {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			if showsOne(v, added) {
				return true
			}
		}
	case map[string]any:
		if id, ok := n["custom_emoji_id"].(string); ok && n["type"] == "custom_emoji" && added[id] {
			return true
		}
		for _, v := range n {
			if showsOne(v, added) {
				return true
			}
		}
	}
	return false
}

// direct is a chat where the owner's Premium counts: not a channel.
func direct(kind string) bool { return kind == "private" || kind == "group" || kind == "supergroup" }

// kindOf is the type of the chat_id parameter, "" when not known. A positive id
// is a person.
func (w *Writer) kindOf(raw json.RawMessage) string {
	var id int64
	if json.Unmarshal(raw, &id) != nil {
		return ""
	}
	if id > 0 {
		return "private"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.chats[id]
}

func (w *Writer) remember(c chat) {
	if c.ID >= 0 || c.Type == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.chats) >= maxChats {
		clear(w.chats)
	}
	w.chats[c.ID] = c.Type
}

// answer is what Telegram's reply to one call says.
type answer struct {
	kind string // the chat's type
	kept bool   // a custom emoji that was added is in it
	rich bool   // it is a rich message
}

func (w *Writer) read(result json.RawMessage, added map[string]bool) (a answer, ok bool) {
	var list []sent
	if json.Unmarshal(result, &list) != nil {
		var one sent
		if json.Unmarshal(result, &one) != nil {
			return a, false // "true" of an inline message
		}
		list = []sent{one}
	}
	for _, m := range list {
		w.remember(m.Chat)
		if m.Chat.Type != "" {
			a.kind = m.Chat.Type
		}
		for _, e := range append(m.Entities, m.CaptionEntities...) {
			a.kept = a.kept || e.Type == "custom_emoji" && added[e.CustomEmojiID]
		}
		a.kept = a.kept || showsOne(m.RichMessage, added)
		a.rich = a.rich || m.RichMessage != nil
	}
	return a, true
}

// learn reads the answer: a message (or an album) Telegram took with custom
// emoji added must show them in its entities. A rich message has no entities:
// finding one in its blocks proves the permission, not finding one proves
// nothing.
func (w *Writer) learn(result json.RawMessage, added map[string]bool, rich bool) {
	a, ok := w.read(result, added)
	switch {
	case !ok || len(added) == 0 || !direct(a.kind): // nothing to learn from
	case a.kept:
		w.set(Allowed)
	case !rich && !a.rich:
		w.set(Denied)
	}
}

// applies reports whether a call is one to rewrite now.
func (w *Writer) applies(ctx context.Context, method string) bool {
	return len(w.marks) > 0 && sends(method) && (w.Enabled == nil || w.Enabled(ctx))
}

// Middleware is what tg.Client.Wrap takes.
func (w *Writer) Middleware(ctx context.Context, method string, body []byte, send tg.Send) (json.RawMessage, error) {
	if !w.applies(ctx, method) {
		return send(ctx, body)
	}
	state := w.Permission()
	var params map[string]json.RawMessage
	if state == Denied || json.Unmarshal(body, &params) != nil || params["inline_message_id"] != nil {
		return send(ctx, body)
	}
	kind := w.kindOf(params["chat_id"])
	c := rewrite(w.marks, params, state == Allowed && direct(kind))
	if c.empty() {
		result, err := send(ctx, body)
		if err == nil {
			w.learn(result, nil, false) // only the chat's type
		}
		return result, err
	}
	result, err := send(ctx, c.body)
	if err == nil {
		w.learn(result, c.text, c.rich)
		return result, nil
	}
	if !maybeOurs(err) {
		return nil, err
	}
	return w.plain(ctx, body, send, kind)
}

// plain sends a refused call once more without the custom emoji: nothing was
// sent, and when this is taken they were the cause.
func (w *Writer) plain(ctx context.Context, body []byte, send tg.Send, kind string) (json.RawMessage, error) {
	result, err := send(ctx, body)
	if err == nil {
		w.learn(result, nil, false)
		if direct(kind) {
			w.set(Denied)
		}
	}
	return result, err
}

// maybeOurs is a refusal the custom emoji may have caused. An edit that changes
// nothing must not be repeated plain: that would take the emoji away.
func maybeOurs(err error) bool {
	var api *tg.APIError
	return errors.As(err, &api) && api.Code == 400 && !strings.Contains(api.Description, "message is not modified")
}
