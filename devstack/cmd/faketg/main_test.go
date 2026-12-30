package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMethodParsing(t *testing.T) {
	for in, want := range map[string]string{"/bot123:abc/getMe": "getMe", "/bot1:x/sendMessage/": "sendMessage"} {
		if got, ok := method(in); !ok || got != want {
			t.Errorf("%s: got %q %v", in, got, ok)
		}
	}
	if _, ok := method("/nope"); ok {
		t.Error("bad path accepted")
	}
}

func TestGetMe(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("GET", "/bot1:x/getMe", nil))
	if !strings.Contains(rec.Body.String(), `"username":"devstack_bot"`) {
		t.Fatal(rec.Body.String())
	}
}

func TestOtherMethod(t *testing.T) {
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("POST", "/bot1:x/setMyCommands", strings.NewReader("a=b")))
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true,"result":true}` {
		t.Fatal(rec.Body.String())
	}
}

func TestGetUpdatesHonoursAndCapsTimeout(t *testing.T) {
	r := httptest.NewRequest("POST", "/bot1:x/getUpdates", strings.NewReader(`{"timeout":999}`))
	r.Header.Set("Content-Type", "application/json")
	if d := timeout(r); d != maxPoll {
		t.Fatalf("cap: %v", d)
	}
	start := time.Now()
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("GET", "/bot1:x/getUpdates?timeout=1", nil))
	if time.Since(start) < time.Second || rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"ok":true,"result":[]}` {
		t.Fatal(time.Since(start), rec.Body.String())
	}
	f := httptest.NewRequest("POST", "/bot1:x/getUpdates", strings.NewReader("timeout=7"))
	f.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if d := timeout(f); d != 7*time.Second {
		t.Fatalf("form: %v", d)
	}
}

func TestGetChatMemberIsDeterministicByIds(t *testing.T) {
	ask := func(chat, user int64) (int, string) {
		rec := httptest.NewRecorder()
		body := `{"chat_id":` + strconv.FormatInt(chat, 10) + `,"user_id":` + strconv.FormatInt(user, 10) + `}`
		r := httptest.NewRequest("POST", "/bot1:x/getChatMember", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		handler(rec, r)
		return rec.Code, rec.Body.String()
	}
	for _, tc := range []struct {
		chat, user int64
		code       int
		want       string
	}{
		{-100, 11, 200, `"status":"member"`},
		{-100, 12, 200, `"status":"left"`},
		{-100, 13, 200, `"status":"restricted","is_member":false`},
		{-100, 14, 200, `"status":"member"`},
		{-1009999, 11, 400, `Bad Request: member list is inaccessible`},
	} {
		code, body := ask(tc.chat, tc.user)
		if code != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("chat %d user %d: %d %s", tc.chat, tc.user, code, body)
		}
	}
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("POST", "/bot1:x/getChatMember", strings.NewReader("{")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a malformed body: %d", rec.Code)
	}
}
