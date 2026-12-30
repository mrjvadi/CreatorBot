package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/store"
)

func TestMusePseudonymsStableAndScoped(t *testing.T) {
	key := []byte(strings.Repeat("a", 32))
	thread, sender := musePseudonyms(key, -42001, 99001)
	againThread, againSender := musePseudonyms(key, -42001, 99001)
	if thread != againThread || sender != againSender {
		t.Fatal("unstable identifiers")
	}
	sameThread, otherSender := musePseudonyms(key, -42001, 99002)
	if sameThread != thread || otherSender == sender {
		t.Fatal("sender separation")
	}
	otherThread, scopedSender := musePseudonyms(key, -42002, 99001)
	if otherThread == thread || scopedSender == sender {
		t.Fatal("chat separation")
	}
	rotatedThread, rotatedSender := musePseudonyms([]byte(strings.Repeat("b", 32)), -42001, 99001)
	if rotatedThread == thread || rotatedSender == sender {
		t.Fatal("key rotation must unlink identities")
	}
	if len(thread) != 21 || len(sender) != 23 {
		t.Fatal("unexpected pseudonym size")
	}
	data, err := json.Marshal(store.MuseTurn{ChatID: -42001, UserID: 99001, Thread: thread, Sender: sender})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "42001") || strings.Contains(string(data), "99001") || strings.Contains(string(data), "ChatID") || strings.Contains(string(data), "UserID") {
		t.Fatal("raw identity leaked")
	}
	var got map[string]any
	if json.Unmarshal(data, &got) != nil || got["thread"] != thread || got["sender"] != sender {
		t.Fatal("missing public identifiers")
	}
}

func TestMuseWorkspaceGroupsAmbientAndPairsByChat(t *testing.T) {
	w := newWorld(t)
	a := w.api
	a.MuseEditor = strings.Repeat("d", 64)
	a.MuseToken = strings.Repeat("e", 64)
	now := time.Now()
	for _, talk := range []store.Talk{{Chat: -42001, User: 99001}, {Chat: -42001, User: 99002}, {Chat: -42002, User: 99001}} {
		if err := w.store.AddMuseAmbient(t.Context(), talk, "ambient", now); err != nil {
			t.Fatal(err)
		}
		if err := w.store.AddExchange(t.Context(), talk, "question", "answer", nil, now); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest("GET", "/muse/v1/workspace", nil)
	req.Header.Set("Authorization", "Bearer "+a.MuseEditor)
	out := httptest.NewRecorder()
	a.MuseHandler(http.NotFoundHandler()).ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("workspace status %d", out.Code)
	}
	var got struct {
		Messages []store.MuseTurn `json:"messages"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 6 {
		t.Fatalf("messages: %d", len(got.Messages))
	}
	threads := map[string]map[string]int{}
	for _, message := range got.Messages {
		if message.Thread == "" || message.Sender == "" {
			t.Fatal("missing identity")
		}
		if threads[message.Thread] == nil {
			threads[message.Thread] = map[string]int{}
		}
		threads[message.Thread][message.Sender]++
	}
	if len(threads) != 2 {
		t.Fatalf("threads: %v", threads)
	}
	for _, senders := range threads {
		for _, count := range senders {
			if count != 2 {
				t.Fatal("ambient and pairs separated")
			}
		}
	}
	if strings.Contains(out.Body.String(), "42001") || strings.Contains(out.Body.String(), "99001") {
		t.Fatal("raw identity leaked")
	}
}
