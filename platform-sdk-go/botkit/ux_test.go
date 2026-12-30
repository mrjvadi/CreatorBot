package botkit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestStyledButtons(t *testing.T) {
	if got := js(BtnPrimary("a", "d")); got != `{"text":"a","callback_data":"d","style":"primary"}` {
		t.Fatal(got)
	}
	if BtnSuccess("a", "d").Style != "success" || BtnDanger("a", "d").Style != "danger" {
		t.Fatal("style")
	}
	if Btn("a", "d").Style != "" {
		t.Fatal("Btn must stay unstyled")
	}
}

func TestCopyBtn(t *testing.T) {
	b := CopyBtn("📋 کپی", "UQabc")
	if js(b) != `{"text":"📋 کپی","copy_text":{"text":"UQabc"}}` {
		t.Fatal(js(b))
	}
	long := strings.Repeat("آ", 256)
	if _, err := CopyBtnErr("x", long); err != nil {
		t.Fatal("256 runes is valid", err)
	}
	for _, v := range []string{"", strings.Repeat("a", 257)} {
		if _, err := CopyBtnErr("x", v); err == nil {
			t.Fatalf("want error for len %d", len(v))
		}
		fb := CopyBtn("x", v)
		if fb.CopyText != nil || fb.CallbackData != CopyNoop {
			t.Fatal("fallback", js(fb))
		}
	}
}

func TestBackHomeTitle(t *testing.T) {
	if b := Back("menu"); b.Text != "↩️ بازگشت" || b.CallbackData != "menu" {
		t.Fatal(b)
	}
	if h := Home("home"); h.Text != "🏠 منوی اصلی" || h.CallbackData != "home" {
		t.Fatal(h)
	}
	if got := Title("💰", "a<b>&"); got != "<b>💰 a&lt;b&gt;&amp;</b>" {
		t.Fatal(got)
	}
	if Title("", "x") != "<b>x</b>" {
		t.Fatal("no icon")
	}
}

func TestSetCommands(t *testing.T) {
	var body map[string]any
	var method string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()
	c, err := tg.New("1:abc", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Name: "x", Client: c, Router: NewRouter()})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetCommands(context.Background(), tg.BotCommand{Command: "wallet", Description: "کیف پول"}); err != nil {
		t.Fatal(err)
	}
	cmds := body["commands"].([]any)
	if method != "setMyCommands" || len(cmds) != 4 || cmds[0].(map[string]any)["command"] != "start" || cmds[3].(map[string]any)["command"] != "wallet" {
		t.Fatal(method, body)
	}
}

func TestSetCommandsForChat(t *testing.T) {
	var bodies []map[string]any
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		methods = append(methods, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()
	c, err := tg.New("1:abc", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Name: "x", Client: c, Router: NewRouter()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := b.SetCommandsForChat(ctx, 77, tg.BotCommand{Command: "new", Description: "آپلود جدید"}); err != nil {
		t.Fatal(err)
	}
	cmds := bodies[0]["commands"].([]any)
	sc := bodies[0]["scope"].(map[string]any)
	if methods[0] != "setMyCommands" || len(cmds) != 4 || cmds[3].(map[string]any)["command"] != "new" ||
		sc["type"] != "chat" || sc["chat_id"].(float64) != 77 {
		t.Fatal(methods, bodies)
	}
	if err := b.DeleteCommandsForChat(ctx, 77); err != nil {
		t.Fatal(err)
	}
	if methods[1] != "deleteMyCommands" || bodies[1]["scope"].(map[string]any)["chat_id"].(float64) != 77 {
		t.Fatal(methods, bodies)
	}
}
