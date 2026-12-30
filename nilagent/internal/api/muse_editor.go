package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/products/kit/panelapi"
	"io"
	"net/http"
	"strconv"

	"strings"
)

func (a *API) museEditor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	key, e := hex.DecodeString(a.MuseEditor)
	want := sha256.Sum256([]byte("Bearer " + a.MuseEditor))
	got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if e != nil || len(key) != 32 || a.MuseToken == a.MuseEditor || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		panelapi.Fail(w, 401, "unauthorized")
		return
	}
	if r.URL.Path == "/muse/v1/chat" {
		if r.Method != "POST" {
			panelapi.Fail(w, 405, "method")
			return
		}
		a.try(w, r)
		return
	}
	ctx := r.Context()
	s, err := a.Settings(ctx)
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	if r.URL.Path == "/muse/v1/workspace" && r.Method == "GET" {
		turns, err := a.Store.MuseTurns(ctx)
		if err != nil {
			a.fail(w, "inbox", err)
			return
		}
		for i, t := range turns {
			turns[i].Thread, turns[i].Sender = musePseudonyms(key, t.ChatID, t.UserID)
			turns[i].Suspicious = learned.Probe(t.Question)
			turns[i].Question = a.Leaks.MuseText(t.Question)
			turns[i].Answer = a.Leaks.MuseText(t.Answer)
		}
		history, err := a.Store.MuseHistory(ctx)
		if err != nil {
			a.fail(w, "history", err)
			return
		}
		panelapi.Reply(w, 200, struct {
			store.MusePolicy
			Catalog  []museItem           `json:"catalog"`
			Version  int64                `json:"version"`
			Messages []store.MuseTurn     `json:"messages"`
			History  []store.MuseRevision `json:"history"`
		}{store.PolicyOf(s), museCatalog(s), s.Version, turns, history})
		return
	}
	if r.Method != "POST" || r.URL.Path != "/muse/v1/policy" {
		panelapi.Fail(w, 405, "method")
		return
	}
	var input struct {
		Version  int64   `json:"version"`
		Rules    *string `json:"rules"`
		Learning *string `json:"learning_guide"`
		Review   *string `json:"review_guide"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	dec.DisallowUnknownFields()
	if r.Header.Get("Content-Type") != "application/json" || dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Rules == nil || input.Learning == nil || input.Review == nil {
		panelapi.Fail(w, 400, "invalid policy")
		return
	}
	if s.Version != input.Version {
		panelapi.Fail(w, 409, "conflict")
		return
	}
	next := s
	next.Persona.Rules, next.Persona.LearningGuide, next.Persona.ReviewGuide = *input.Rules, *input.Learning, *input.Review
	next = next.Clean()
	p := store.PolicyOf(next)
	if next.Validate() != nil || strings.TrimSpace(p.Review) == "" || a.Leaks.Leaks(p.Rules+" "+p.Learning+" "+p.Review) {
		panelapi.Fail(w, 422, "invalid policy")
		return
	}
	if p == store.PolicyOf(s) {
		panelapi.Fail(w, 422, "unchanged")
		return
	}
	err = a.Store.MuseSave(ctx, s, p, a.Now())
	if errors.Is(err, store.ErrVersion) {
		panelapi.Fail(w, 409, "conflict")
		return
	}
	if err != nil {
		a.fail(w, "muse save", err)
		return
	}
	panelapi.Reply(w, 200, map[string]int64{"version": s.Version + 1})
}

// musePseudonyms keeps identities stable within an editor key and separates
// senders across chats, so unrelated conversations cannot be linked.
func musePseudonyms(key []byte, chat, user int64) (string, string) {
	pseudonym := func(domain, value string) string {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(domain + "\x00" + value))
		return hex.EncodeToString(mac.Sum(nil)[:8])
	}
	chatID := strconv.FormatInt(chat, 10)
	return "chat_" + pseudonym("thread", chatID), "person_" + pseudonym("sender", chatID+":"+strconv.FormatInt(user, 10))
}
