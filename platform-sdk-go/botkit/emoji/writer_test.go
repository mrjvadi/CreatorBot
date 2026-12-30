package emoji

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// telegram is a fake Bot API: it answers with a message whose entities mirror
// the tg-emoji of the request when premium.
type telegram struct {
	mu      sync.Mutex
	bodies  []string
	premium bool
	refuse  string // a 400 description for a request holding custom emoji
	kind    string // chat type answered
}

func (f *telegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	body := string(raw)
	f.bodies = append(f.bodies, body)
	custom := strings.Contains(body, "tg-emoji") || strings.Contains(body, "icon_custom_emoji_id")
	if custom && f.refuse != "" {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": f.refuse})
		return
	}
	var entities []tg.MessageEntity
	if f.premium {
		for _, part := range strings.Split(body, `emoji-id=\"`)[1:] {
			id, _, _ := strings.Cut(part, `\"`)
			entities = append(entities, tg.MessageEntity{Type: "custom_emoji", CustomEmojiID: id})
		}
	}
	msg := map[string]any{"message_id": 1, "chat": map[string]any{"id": -5, "type": f.kind}, "entities": entities}
	var result any = msg
	if strings.HasSuffix(r.URL.Path, "sendMediaGroup") {
		result = []any{msg}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *telegram) last() string { f.mu.Lock(); defer f.mu.Unlock(); return f.bodies[len(f.bodies)-1] }

func (f *telegram) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.bodies) }

func start(t *testing.T, p Pack, f *telegram) (*tg.Client, *Writer) {
	t.Helper()
	if f.kind == "" {
		f.kind = "private"
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := tg.New("1:x", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(p)
	c.Wrap(w.Middleware)
	return c, w
}

func kb() *tg.InlineKeyboardMarkup {
	return &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{{Text: "✅ عضو شدم", CallbackData: "j", Style: "success"}}}}
}

const (
	hasIcon = `"icon_custom_emoji_id":"id-approved"`
	hasText = `emoji-id=\"`
)

// escaped makes the JSON body readable: Marshal writes < > as <.
func escaped(s string) string {
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(s)
}

func send(t *testing.T, c *tg.Client, chat int64) {
	t.Helper()
	if _, err := c.SendMessage(context.Background(), chat, "✅ شد", kb()); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyPackChangesNothing(t *testing.T) {
	empty, err := Parse(builtin)
	if err != nil {
		t.Fatal(err)
	}
	for i := range empty.Entries {
		empty.Entries[i].ID = ""
	}
	a, b := &telegram{}, &telegram{}
	with, _ := start(t, empty, a)
	without, _ := start(t, empty, b)
	without.Wrap(nil)
	send(t, with, 7)
	send(t, without, 7)
	if a.last() != b.last() {
		t.Fatalf("\n%s\n%s", a.last(), b.last())
	}
}

func TestOwnerWithPremium(t *testing.T) {
	f := &telegram{premium: true}
	c, w := start(t, uploaded(t), f)
	send(t, c, 7)
	if got := escaped(f.last()); !strings.Contains(got, hasText) || strings.Contains(got, hasIcon) {
		t.Fatalf("unknown changes text only: %s", got)
	}
	if w.Permission() != Allowed {
		t.Fatal("not learnt")
	}
	send(t, c, 7)
	if got := f.last(); !strings.Contains(got, hasIcon) || !strings.Contains(got, `"text":"عضو شدم"`) || !strings.Contains(got, `"style":"success"`) {
		t.Fatalf("buttons: %s", got)
	}
	w.now = func() time.Time { return time.Now().Add(trustFor) }
	if w.Permission() != Unknown {
		t.Fatal("trust does not end")
	}
}

func TestOwnerWithoutPremium(t *testing.T) {
	f := &telegram{}
	c, w := start(t, uploaded(t), f)
	send(t, c, 7)
	if w.Permission() != Denied {
		t.Fatal("a dropped entity is a refusal")
	}
	send(t, c, 7)
	if got := escaped(f.last()); strings.Contains(got, hasText) || strings.Contains(got, hasIcon) || !strings.Contains(got, "✅ عضو شدم") {
		t.Fatalf("denied leaves all alone: %s", got)
	}
	w.now = func() time.Time { return time.Now().Add(retryAfter) }
	f.premium = true
	send(t, c, 7)
	if w.Permission() != Allowed {
		t.Fatal("not tried again")
	}
	f.premium = false
	send(t, c, 7)
	if w.Permission() != Denied {
		t.Fatal("allowed does not turn back")
	}
}

func TestRefusedWithAnError(t *testing.T) {
	f := &telegram{refuse: "Bad Request: DOCUMENT_INVALID"}
	c, w := start(t, uploaded(t), f)
	send(t, c, 7)
	if f.count() != 2 || strings.Contains(escaped(f.last()), hasText) || w.Permission() != Denied {
		t.Fatalf("calls %d, %s", f.count(), f.last())
	}
}

func TestNotModifiedIsNotSentPlain(t *testing.T) {
	f := &telegram{refuse: "Bad Request: message is not modified"}
	c, w := start(t, uploaded(t), f)
	err := c.EditMessageText(context.Background(), 7, 1, "✅", nil)
	if err == nil || f.count() != 1 || w.Permission() != Unknown {
		t.Fatalf("%v, %d calls", err, f.count())
	}
}

func TestChannelsAndUnknownChats(t *testing.T) {
	f := &telegram{premium: true, kind: "channel"}
	c, w := start(t, uploaded(t), f)
	w.set(Allowed)
	send(t, c, -5)
	send(t, c, -5)
	if got := f.last(); strings.Contains(got, hasIcon) {
		t.Fatalf("channel buttons changed: %s", got)
	}
	f.premium = false
	send(t, c, -5)
	if w.Permission() != Allowed {
		t.Fatal("a channel says nothing about the owner")
	}
	g := &telegram{premium: true, kind: "supergroup"}
	gc, gw := start(t, uploaded(t), g)
	gw.set(Allowed)
	send(t, gc, -5)
	if strings.Contains(g.last(), hasIcon) {
		t.Fatal("unknown chat gets buttons")
	}
	send(t, gc, -5)
	if !strings.Contains(g.last(), hasIcon) {
		t.Fatal("a known group does not")
	}
}

func TestOtherSendPaths(t *testing.T) {
	f := &telegram{premium: true}
	c, w := start(t, uploaded(t), f)
	ctx := context.Background()
	w.set(Allowed)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := c.SendFileOpts(ctx, 7, "photo", "F", "✅", tg.SendOpts{ParseMode: "HTML", ReplyMarkup: kb()})
	must(err)
	if got := escaped(f.last()); !strings.Contains(got, `"caption":"<tg-emoji`) || !strings.Contains(got, hasIcon) {
		t.Fatalf("caption: %s", got)
	}
	_, err = c.SendMediaGroupExt(ctx, 7, []tg.InputMediaExt{{Type: "photo", Media: "A", Caption: "✅", ParseMode: "HTML"}, {Type: "photo", Media: "B", Caption: "✅"}}, false)
	must(err)
	if got := escaped(f.last()); strings.Count(got, "<tg-emoji") != 1 {
		t.Fatalf("album: %s", got)
	}
	must(c.EditMessageCaption(ctx, 7, 1, "✅", kb()))
	if got := escaped(f.last()); !strings.Contains(got, "<tg-emoji") || !strings.Contains(got, hasIcon) {
		t.Fatalf("edit caption: %s", got)
	}
	must(c.EditMessageReplyMarkup(ctx, 7, 1, kb()))
	if !strings.Contains(f.last(), hasIcon) {
		t.Fatal("markup edit")
	}
	_, err = c.CopyMessage(ctx, 7, 8, 9, tg.CopyOpts{Caption: "✅", CaptionSet: true, ParseMode: "HTML"})
	must(err)
	if got := escaped(f.last()); !strings.Contains(got, "<tg-emoji") {
		t.Fatalf("copy: %s", got)
	}
	_, err = c.ForwardMessage(ctx, 7, 8, 9, false)
	must(err)
}

func TestLeftAlone(t *testing.T) {
	f := &telegram{premium: true}
	c, w := start(t, uploaded(t), f)
	ctx := context.Background()
	w.set(Allowed)
	reply := map[string]any{"keyboard": [][]map[string]string{{{"text": "✅ بله"}}}}
	for _, o := range []tg.SendOpts{
		{}, // no parse mode: plain text
		{ParseMode: "MarkdownV2"},
		{CaptionEntities: []tg.MessageEntity{{Type: "bold", Length: 1}}},
	} {
		o.Markup = reply
		if _, err := c.SendMessageOpts(ctx, 7, "✅", o); err != nil {
			t.Fatal(err)
		}
		if got := f.last(); strings.Contains(got, "custom_emoji") || strings.Contains(got, "tg-emoji") || !strings.Contains(got, "✅ بله") {
			t.Fatalf("changed: %s", got)
		}
	}
	w.Enabled = func(context.Context) bool { return false }
	send(t, c, 7)
	if got := escaped(f.last()); strings.Contains(got, hasText) || strings.Contains(got, hasIcon) {
		t.Fatalf("switched off: %s", got)
	}
}
