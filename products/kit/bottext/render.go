package bottext

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Reasons recorded when an owner's text is replaced by the default.
const (
	ReasonInvalid = "invalid"
	ReasonEmpty   = "empty"
	ReasonTooLong = "too_long"
	ReasonRefused = "telegram_refused"
)

// Rendered is a message ready for parse_mode=HTML.
type Rendered struct {
	HTML string
	// Custom is true when it is the owner's version and not the default.
	Custom bool
}

// Render builds the message of key with values, in the language of ctx.
func (b *Book) Render(ctx context.Context, key string, values Values) (Rendered, error) {
	p := b.in(b.code(ctx))
	t, ok := p.texts[key]
	if !ok {
		return Rendered{}, fmt.Errorf("bottext: unknown text %q", key)
	}
	stored := storeKey(p.code, key)
	if o := b.snapshot(ctx).Overrides[stored]; o.Value != nil {
		out, reason := p.build(ctx, t, *o.Value, values)
		if reason == "" {
			return Rendered{HTML: out, Custom: true}, nil
		}
		b.report(ctx, stored, reason)
	}
	return Rendered{HTML: p.fallback(ctx, t, values)}, nil
}

// Plain is Render without its styles, for a button answer or a notice that
// takes no markup.
func (b *Book) Plain(ctx context.Context, key string, values Values) (string, error) {
	r, err := b.Render(ctx, key, values)
	if err != nil {
		return "", err
	}
	// Every leaf of r.HTML is escaped, so each "<" left in it opens a tag.
	return html.UnescapeString(anyTag.ReplaceAllString(r.HTML, "")), nil
}

var anyTag = regexp.MustCompile(`<[^>]*>`)

// build renders one source, or says why it cannot be sent.
func (p *page) build(ctx context.Context, t Text, src string, values Values) (string, string) {
	values = p.withButtons(ctx, t, values)
	vars := byName(p.reg.vars(t))
	nodes, err := Parse(strings.TrimSpace(src))
	if err == nil {
		err = checkNames(t, vars, nodes)
	}
	if err != nil {
		return "", ReasonInvalid
	}
	filled := fill(nodes, vars, values, p.book.resolve(ctx, nodes), false)
	visible := plain(filled)
	switch {
	case strings.TrimSpace(visible) == "":
		return "", ReasonEmpty
	case units(visible) > t.max():
		return "", ReasonTooLong
	}
	return HTML(filled), ""
}

// fallback renders the default. Check proves it fits, except for long service
// key values, where its text is cut and sent without styles.
func (p *page) fallback(ctx context.Context, t Text, values Values) string {
	out, reason := p.build(ctx, t, t.Default, values)
	if reason == "" {
		return out
	}
	vars := byName(p.reg.vars(t))
	nodes, err := Parse(t.Default)
	if err != nil {
		return escape(cut(t.Default, t.max()))
	}
	values = p.withButtons(ctx, t, values)
	return escape(cut(plain(fill(nodes, vars, values, p.book.resolve(ctx, nodes), false)), t.max()))
}

// resolve asks for the service keys of the owner's text, all in one request.
// It runs on the tree before any value is placed, so a user's words can never
// name a key.
func (b *Book) resolve(ctx context.Context, nodes []Node) map[string]string {
	var names []string
	seen := map[string]bool{}
	walk(nodes, func(n *Node) {
		if n.Type == NodeKey && !seen[n.Name] {
			seen[n.Name] = true
			names = append(names, n.Name)
		}
	})
	if b.keys == nil || len(names) == 0 {
		return nil
	}
	// A value never holds a zero byte, so it separates them safely.
	got := strings.Split(b.keys.Render(ctx, "{{"+strings.Join(names, "}}\x00{{")+"}}"), "\x00")
	if len(got) != len(names) {
		return nil
	}
	out := make(map[string]string, len(names))
	for i, name := range names {
		out[name] = cleanOwner(got[i])
	}
	return out
}

// Send renders key and hands it to send. When Telegram refuses the owner's
// version as a message, the default is sent once instead and the failure is
// recorded for the owner.
func (b *Book) Send(ctx context.Context, key string, values Values, send func(html string) error) error {
	r, err := b.Render(ctx, key, values)
	if err != nil {
		return err
	}
	err = send(r.HTML)
	if err == nil || !r.Custom || !refused(err) {
		return err
	}
	p := b.in(b.code(ctx))
	b.report(ctx, storeKey(p.code, key), ReasonRefused)
	return send(p.fallback(ctx, p.texts[key], values))
}

// refused reports Telegram rejecting the message itself, which another text
// can cure, as opposed to the chat or the network.
func refused(err error) bool {
	var api *tg.APIError
	if !errors.As(err, &api) || api.Code != 400 {
		return false
	}
	d := strings.ToLower(api.Description)
	for _, s := range []string{"can't parse entities", "message is too long", "caption is too long",
		"message text is empty", "text must be non-empty", "wrong http url", "unsupported url protocol"} {
		if strings.Contains(d, s) {
			return true
		}
	}
	return false
}
