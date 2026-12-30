package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func call(t *testing.T, w *world, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if strings.HasPrefix(path, "/_ctl/") {
		w.control(rec, r)
	} else {
		m, _ := method_(path)
		w.api(rec, r, tokenOf(path), m)
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func method_(p string) (string, bool) { return method(p) }

func newTestWorld(t *testing.T) *world {
	w := newWorld()
	if _, err := w.register("wbot", "11:aaa", 0, false); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestAUserTalksToTwoBotsIndependently(t *testing.T) {
	w := newTestWorld(t)
	_, _ = w.register("abot", "22:bbb", 0, false)
	call(t, w, "POST", "/_ctl/wbot/say", `{"user_id":5,"text":"/start"}`)
	call(t, w, "POST", "/_ctl/abot/say", `{"user_id":5,"text":"/start"}`)
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"offset":0,"timeout":0}`)
	if got := u["result"].([]any); len(got) != 1 {
		t.Fatalf("%v", u)
	}
	first := u["result"].([]any)[0].(map[string]any)
	ent := first["message"].(map[string]any)["entities"].([]any)
	if len(ent) != 1 {
		t.Fatalf("a command needs its entity: %v", first)
	}
	// Acknowledged by the next offset.
	id := int64(first["update_id"].(float64))
	_, u = call(t, w, "POST", "/bot11:aaa/getUpdates", `{"offset":`+itoa(id+1)+`,"timeout":0}`)
	if len(u["result"].([]any)) != 0 {
		t.Fatalf("acknowledged update came back: %v", u)
	}
	_, u = call(t, w, "POST", "/bot22:bbb/getUpdates", `{"timeout":0}`)
	if len(u["result"].([]any)) != 1 {
		t.Fatalf("the other bot lost its update: %v", u)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestPressDeliversACallbackForTheRightButtonAndRefusesAMissingOne(t *testing.T) {
	w := newTestWorld(t)
	code, _ := call(t, w, "POST", "/bot11:aaa/sendMessage",
		`{"chat_id":5,"text":"hi","parse_mode":"HTML","reply_markup":{"inline_keyboard":[[{"text":"Yes","callback_data":"y:1"},{"text":"No","callback_data":"n"}]]}}`)
	if code != 200 {
		t.Fatal(code)
	}
	if code, _ := call(t, w, "POST", "/_ctl/wbot/press", `{"user_id":5,"label":"Nope"}`); code != 404 {
		t.Fatalf("a missing button: %d", code)
	}
	if code, _ := call(t, w, "POST", "/_ctl/wbot/press", `{"user_id":5,"label":"Yes"}`); code != 200 {
		t.Fatal(code)
	}
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"timeout":0}`)
	cq := u["result"].([]any)[0].(map[string]any)["callback_query"].(map[string]any)
	if cq["data"] != "y:1" || cq["from"].(map[string]any)["id"].(float64) != 5 || cq["message"].(map[string]any)["message_id"].(float64) != 1 {
		t.Fatalf("%v", cq)
	}
}

func TestSharedUsersArriveAsUsersShared(t *testing.T) {
	w := newTestWorld(t)
	call(t, w, "POST", "/_ctl/wbot/share", `{"user_id":5,"request_id":7,"users":[42]}`)
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"timeout":0}`)
	us := u["result"].([]any)[0].(map[string]any)["message"].(map[string]any)["users_shared"].(map[string]any)
	if us["request_id"].(float64) != 7 || us["users"].([]any)[0].(map[string]any)["user_id"].(float64) != 42 {
		t.Fatalf("%v", us)
	}
}

func TestLikeTelegramItRefusesWhatABotGetsWrong(t *testing.T) {
	w := newTestWorld(t)
	for name, body := range map[string]string{
		"unescaped angle":     `{"chat_id":5,"text":"a <b c","parse_mode":"HTML"}`,
		"unclosed tag":        `{"chat_id":5,"text":"<b>x","parse_mode":"HTML"}`,
		"unsupported tag":     `{"chat_id":5,"text":"<div>x</div>","parse_mode":"HTML"}`,
		"too long":            `{"chat_id":5,"text":"` + strings.Repeat("x", 4097) + `"}`,
		"empty":               `{"chat_id":5,"text":" "}`,
		"long callback":       `{"chat_id":5,"text":"x","reply_markup":{"inline_keyboard":[[{"text":"a","callback_data":"` + strings.Repeat("d", 65) + `"}]]}}`,
		"button with nothing": `{"chat_id":5,"text":"x","reply_markup":{"inline_keyboard":[[{"text":"a"}]]}}`,
	} {
		if code, _ := call(t, w, "POST", "/bot11:aaa/sendMessage", body); code != 400 {
			t.Errorf("%s: accepted (%d)", name, code)
		}
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/sendMessage", `{"chat_id":5,"text":"<b>ok</b> &lt; <a href=\"https://x\">l</a>","parse_mode":"HTML"}`); code != 200 {
		t.Errorf("valid html refused: %d", code)
	}
}

func TestEditDeleteAndNotModified(t *testing.T) {
	w := newTestWorld(t)
	call(t, w, "POST", "/bot11:aaa/sendMessage", `{"chat_id":5,"text":"one"}`)
	if code, _ := call(t, w, "POST", "/bot11:aaa/editMessageText", `{"chat_id":5,"message_id":1,"text":"one"}`); code != 400 {
		t.Fatalf("not modified accepted: %d", code)
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/editMessageText", `{"chat_id":5,"message_id":1,"text":"two"}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/editMessageText", `{"chat_id":5,"message_id":9,"text":"two"}`); code != 400 {
		t.Fatalf("editing nothing accepted: %d", code)
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/deleteMessage", `{"chat_id":5,"message_id":1}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/deleteMessage", `{"chat_id":5,"message_id":1}`); code != 400 {
		t.Fatalf("deleting twice accepted: %d", code)
	}
	_, h := call(t, w, "GET", "/_ctl/wbot/chat/5", "")
	m := h["messages"].([]any)[0].(map[string]any)
	if m["deleted"] != true || m["text"] != "two" {
		t.Fatalf("history must keep the deleted message: %v", m)
	}
}

func TestRevokedBlockedAndUnknownTokens(t *testing.T) {
	w := newTestWorld(t)
	_, _ = w.register("dead", "33:zzz", 0, true)
	if code, _ := call(t, w, "POST", "/bot33:zzz/getMe", ""); code != 401 {
		t.Fatalf("revoked: %d", code)
	}
	if code, _ := call(t, w, "POST", "/botnonsense/getMe", ""); code != 401 {
		t.Fatalf("malformed token: %d", code)
	}
	if code, r := call(t, w, "POST", "/bot99:fresh/getMe", ""); code != 200 || r["result"].(map[string]any)["username"] != "devstack_bot" {
		t.Fatalf("legacy bot: %d %v", code, r)
	}
	call(t, w, "POST", "/_ctl/wbot/block", `{"user_id":5,"blocked":true}`)
	if code, _ := call(t, w, "POST", "/bot11:aaa/sendMessage", `{"chat_id":5,"text":"x"}`); code != 403 {
		t.Fatalf("blocked: %d", code)
	}
}

func TestALongPollWakesWhenAnUpdateArrives(t *testing.T) {
	w := newTestWorld(t)
	done := make(chan map[string]any, 1)
	go func() {
		r := httptest.NewRequest("POST", "/bot11:aaa/getUpdates", strings.NewReader(`{"timeout":5}`))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		w.api(rec, r, "11:aaa", "getUpdates")
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		done <- out
	}()
	time.Sleep(100 * time.Millisecond)
	call(t, w, "POST", "/_ctl/wbot/say", `{"user_id":5,"text":"hello"}`)
	select {
	case out := <-done:
		if len(out["result"].([]any)) != 1 {
			t.Fatalf("%v", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the poll did not wake")
	}
}

var _ = http.StatusOK

func TestAnUpdateAfterAnAcknowledgedOneIsStillDelivered(t *testing.T) {
	w := newTestWorld(t)
	call(t, w, "POST", "/_ctl/wbot/say", `{"user_id":5,"text":"one"}`)
	call(t, w, "POST", "/_ctl/wbot/say", `{"user_id":5,"text":"two"}`)
	_, u0 := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"timeout":0}`)
	first := int64(u0["result"].([]any)[0].(map[string]any)["update_id"].(float64))
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"offset":`+itoa(first+1)+`,"timeout":0}`)
	got := u["result"].([]any)
	if len(got) != 1 || int64(got[0].(map[string]any)["update_id"].(float64)) != first+1 {
		t.Fatalf("the next update must survive the acknowledgement: %v", u)
	}
}

func TestAFreshFaketgNeverHandsOutIdsBelowAnEarlierOffset(t *testing.T) {
	w := newTestWorld(t)
	call(t, w, "POST", "/_ctl/wbot/say", `{"user_id":5,"text":"one"}`)
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"timeout":0}`)
	if id := int64(u["result"].([]any)[0].(map[string]any)["update_id"].(float64)); id < 1_000_000_000_000 {
		t.Fatalf("ids must start at the clock so a restart stays above an old offset: %d", id)
	}
}

func TestGetChatResolvesNamesStablyAndRefusesUnknownOnes(t *testing.T) {
	w := newTestWorld(t)
	_, a := call(t, w, "POST", "/bot11:aaa/getChat", `{"chat_id":"@MyChan"}`)
	_, b := call(t, w, "POST", "/bot11:aaa/getChat", `{"chat_id":"@mychan"}`)
	ra, rb := a["result"].(map[string]any), b["result"].(map[string]any)
	if ra["id"] != rb["id"] || ra["id"].(float64) > -1_000_000_000_000 || ra["type"] != "channel" {
		t.Fatalf("%v %v", ra, rb)
	}
	if code, _ := call(t, w, "POST", "/bot11:aaa/getChat", `{"chat_id":"@nochan_x"}`); code != 400 {
		t.Fatalf("unknown channel: %d", code)
	}
	if _, c := call(t, w, "POST", "/bot11:aaa/getChat", `{"chat_id":-1001234567890}`); c["result"].(map[string]any)["id"].(float64) != -1001234567890 {
		t.Fatalf("%v", c)
	}
}

func TestPressCanBeForcedAndCanComeFromAnotherUser(t *testing.T) {
	w := newTestWorld(t)
	call(t, w, "POST", "/bot11:aaa/sendMessage", `{"chat_id":5,"text":"x","reply_markup":{"inline_keyboard":[[{"text":"Go","callback_data":"go:1"}]]}}`)
	if code, _ := call(t, w, "POST", "/_ctl/wbot/press", `{"user_id":6,"chat_id":5,"data":"go:1"}`); code != 200 {
		t.Fatalf("another user pressing in chat 5: %d", code)
	}
	if code, _ := call(t, w, "POST", "/_ctl/wbot/press", `{"user_id":5,"data":"old:9","message_id":1}`); code != 404 {
		t.Fatalf("a button that is not there must be refused without force: %d", code)
	}
	if code, _ := call(t, w, "POST", "/_ctl/wbot/press", `{"user_id":5,"data":"old:9","message_id":1,"force":true}`); code != 200 {
		t.Fatalf("forced: %d", code)
	}
	_, u := call(t, w, "POST", "/bot11:aaa/getUpdates", `{"timeout":0}`)
	cq := u["result"].([]any)[0].(map[string]any)["callback_query"].(map[string]any)
	if cq["from"].(map[string]any)["id"].(float64) != 6 || cq["message"].(map[string]any)["chat"].(map[string]any)["id"].(float64) != 5 {
		t.Fatalf("%v", cq)
	}
}
