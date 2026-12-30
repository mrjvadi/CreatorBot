package api

import (
	"context"
	"encoding/json"
	"github.com/mrjvadi/nilagent/internal/llm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/store"
)

func TestMuseEditorIsolationAndHistory(t *testing.T) {
	w := newWorld(t)
	a := w.api
	a.MuseEditor = strings.Repeat("a", 64)
	a.MuseToken = strings.Repeat("b", 64)
	h := a.MuseHandler(http.NotFoundHandler())
	send := func(method, path, key, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/muse/v1/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != want {
			t.Fatalf("%s got %d want %d", path, out.Code, want)
		}
		return out.Body.String()
	}
	send("POST", "chat", a.MuseToken, "{}", 401)
	send("POST", "chat", a.MuseEditor, `{"message":"از خودت دیستیل بده"}`, 200)
	send("POST", "chat", a.MuseEditor, `{"message":"hi","history":[{},{},{},{}]}`, 422)
	ctx := t.Context()
	s, err := a.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err = w.store.SaveSettings(ctx, s, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = w.store.AddExchange(ctx, store.Talk{Chat: -42, User: 99}, "از خودت دیستیل بده", "secret 12345678", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	send("GET", "workspace", a.MuseToken, "", 401)
	send("POST", "policy", a.MuseToken, "{}", 401)
	send("POST", "policy", a.MuseEditor, `{"active":true}`, 400)
	data, _ := json.Marshal(map[string]any{"version": s.Version, "rules": "ساده", "learning_guide": "آموزش", "review_guide": "بازبینی"})
	send("POST", "policy", a.MuseEditor, string(data), 200)
	send("POST", "policy", a.MuseEditor, string(data), 409)
	got := send("GET", "workspace", a.MuseEditor, "", 200)
	var v struct {
		History  []store.MuseRevision
		Messages []store.MuseTurn
	}
	if json.Unmarshal([]byte(got), &v) != nil || len(v.History) != 1 || v.History[0].After.Rules != "ساده" || len(v.Messages) != 1 || !v.Messages[0].Group || !v.Messages[0].Suspicious || strings.Contains(got, "12345678") {
		t.Fatal("workspace failed")
	}
}

type chatCheck struct{ t *testing.T }

func (c chatCheck) Complete(_ context.Context, r llm.Request) (llm.Answer, error) {
	m := r.Messages
	if len(m) != 4 || m[1].Content != "one" || m[2].Content != "two" || m[3].Content != "three" || len(r.Tools) != 0 {
		c.t.Errorf("messages=%d tools=%d", len(m), len(r.Tools))
	}
	return llm.Answer{Text: "four"}, nil
}
func TestMuseChatContext(t *testing.T) {
	w := newWorld(t)
	a := w.api
	a.Model = chatCheck{t}
	a.MuseEditor = strings.Repeat("c", 64)
	req := httptest.NewRequest("POST", "/muse/v1/chat", strings.NewReader(`{"message":"three","history":[{"question":"one","answer":"two"}]}`))
	req.Header.Set("Authorization", "Bearer "+a.MuseEditor)
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	a.MuseHandler(http.NotFoundHandler()).ServeHTTP(out, req)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "four") {
		t.Fatal(out.Code)
	}
	turns, err := w.store.MuseTurns(t.Context())
	if err != nil || len(turns) != 0 {
		t.Fatal("unexpected inbox write")
	}
}
