package tg

import (
	"context"
	"encoding/json"
	"testing"
)

func TestButtonJSONShape(t *testing.T) {
	b, _ := json.Marshal(InlineKeyboardButton{Text: "x", CallbackData: "d", Style: "primary"})
	if string(b) != `{"text":"x","callback_data":"d","style":"primary"}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(InlineKeyboardButton{Text: "x", CopyText: &CopyTextButton{Text: "v"}})
	if string(b) != `{"text":"x","copy_text":{"text":"v"}}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(InlineKeyboardButton{Text: "x", CallbackData: "d"})
	if string(b) != `{"text":"x","callback_data":"d"}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(KeyboardButton{Text: "k", Style: "danger"})
	if string(b) != `{"text":"k","style":"danger"}` {
		t.Fatal(string(b))
	}
}

func TestSetMyCommands(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(m string, p map[string]any) (int, string) {
		return 200, `{"ok":true,"result":true}`
	}}
	srv, c := f.serve()
	defer srv.Close()
	err := c.SetMyCommands(context.Background(), []BotCommand{{"start", "منوی اصلی"}})
	if err != nil || f.calls[0] != "setMyCommands" {
		t.Fatal(err, f.calls)
	}
	cmds := f.last["commands"].([]any)
	if cmds[0].(map[string]any)["command"] != "start" {
		t.Fatal(f.last)
	}
}

func TestScopedCommands(t *testing.T) {
	f := &fakeAPI{t: t, handler: func(m string, p map[string]any) (int, string) {
		return 200, `{"ok":true,"result":true}`
	}}
	srv, c := f.serve()
	defer srv.Close()
	ctx := context.Background()

	if err := c.SetMyCommandsForChat(ctx, 42, []BotCommand{{"new", "آپلود جدید"}}); err != nil {
		t.Fatal(err)
	}
	sc := f.last["scope"].(map[string]any)
	if f.calls[0] != "setMyCommands" || sc["type"] != "chat" || sc["chat_id"].(float64) != 42 {
		t.Fatal(f.calls, f.last)
	}
	if f.last["commands"].([]any)[0].(map[string]any)["command"] != "new" {
		t.Fatal(f.last)
	}

	// a negative id (a group) is kept as is
	if err := c.SetMyCommandsScoped(ctx, ScopeChat(-1001), nil); err != nil {
		t.Fatal(err)
	}
	if f.last["scope"].(map[string]any)["chat_id"].(float64) != -1001 || len(f.last["commands"].([]any)) != 0 {
		t.Fatal(f.last)
	}

	// the default scope has no chat_id
	if err := c.SetMyCommandsScoped(ctx, ScopeDefault(), []BotCommand{{"start", "منوی اصلی"}}); err != nil {
		t.Fatal(err)
	}
	sc = f.last["scope"].(map[string]any)
	if _, has := sc["chat_id"]; has || sc["type"] != "default" {
		t.Fatal(sc)
	}

	if err := c.DeleteMyCommandsForChat(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if f.calls[len(f.calls)-1] != "deleteMyCommands" || f.last["scope"].(map[string]any)["chat_id"].(float64) != 42 {
		t.Fatal(f.calls, f.last)
	}

	// the unscoped call is unchanged: no scope key
	if err := c.SetMyCommands(ctx, []BotCommand{{"start", "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, has := f.last["scope"]; has {
		t.Fatal("SetMyCommands must stay scope-less", f.last)
	}
}
