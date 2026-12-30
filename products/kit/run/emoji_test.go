package run

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/features"
	"github.com/mrjvadi/products/kit/htmlcheck"
)

type switchSet map[string]bool

func (s switchSet) On(_ context.Context, key string) bool { return s[key] }

func TestCustomEmojiSwitchAndHTML(t *testing.T) {
	var sent struct {
		Text string `json:"text"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &sent); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1,"chat":{"id":7,"type":"private"}}}`))
	}))
	defer srv.Close()
	c, err := tg.New("1:x", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	p := emoji.Default()
	p.Entries = append([]emoji.Entry(nil), p.Entries...)
	for i := range p.Entries {
		p.Entries[i].ID = "5368324170671202286"
	}
	on := switchSet{}
	wearPack(c, p, on, nil)
	const text = `<b>✅ شد</b> <i>⚠️ دقت</i> <a href="https://e.x/?a=1&amp;b=✅">✅</a> <code>✅</code> &lt;💰&gt;`
	send := func() string {
		if _, err := c.SendMessage(context.Background(), 7, text, nil); err != nil {
			t.Fatal(err)
		}
		return sent.Text
	}
	if got := send(); got != text {
		t.Fatalf("switched off: %s", got)
	}
	on[features.CustomEmojiKey] = true
	got := send()
	if strings.Count(got, "<tg-emoji") != 3 {
		t.Fatalf("wrapped: %s", got)
	}
	if problem := htmlcheck.ValidateHTML(got); problem != "" {
		t.Fatalf("html: %s: %s", problem, got)
	}
}

func TestCustomEmojiFeature(t *testing.T) {
	if err := (features.Catalogue{features.CustomEmoji("x")}).Check(); err != nil {
		t.Fatal(err)
	}
	f := features.CustomEmoji("x")
	if !f.Default || f.Fa == "feature.custom_emoji" || f.HelpFa == "feature.custom_emoji.help" {
		t.Fatalf("%+v", f)
	}
}
