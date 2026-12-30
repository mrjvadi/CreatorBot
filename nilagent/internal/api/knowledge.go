package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/store"
)

type entryView struct {
	ID          int64         `json:"id"`
	Kind        string        `json:"kind"`
	Subject     string        `json:"subject"`
	Question    string        `json:"question"`
	Answer      string        `json:"answer"`
	Lang        string        `json:"lang"`
	Verdict     string        `json:"verdict"`
	CorrectText string        `json:"correct_text"`
	Sources     []bank.Source `json:"sources"`
	Confidence  float64       `json:"confidence"`
	LearnedAt   time.Time     `json:"learned_at"`
	CheckedAt   time.Time     `json:"checked_at"`
	ExpiresAt   time.Time     `json:"expires_at"`
	ChangedAt   *time.Time    `json:"changed_at"`
	Hits        int64         `json:"hits"`
	Locked      bool          `json:"locked"`
	// Topic and Keywords are what a shared answer is found by.
	Topic    string   `json:"topic"`
	Keywords []string `json:"keywords"`
}

func viewEntry(e bank.Entry) entryView {
	return entryView{e.ID, e.Kind, e.Subject, e.Question, e.Answer, e.Lang, e.Verdict, e.CorrectText, panelapi.List(e.Sources),
		e.Confidence, e.LearnedAt, e.CheckedAt, e.ExpiresAt, e.ChangedAt, e.Hits, e.Locked,
		e.Topic, panelapi.List(e.Keywords)}
}

type entryDetail struct {
	entryView
	History []bank.Old `json:"history"`
}

func unprocessable(w http.ResponseWriter, field, reason string) {
	panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": reason, "field": field})
}

func (a *API) knowledge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.EntryFilter{Text: strings.TrimSpace(q.Get("q")), Kind: q.Get("kind"), Age: q.Get("age"), Now: a.Now()}
	f.Limit, f.Offset = page(r)
	switch {
	case f.Kind != "" && !slices.Contains(bank.Kinds(), f.Kind):
		unprocessable(w, "kind", "unknown kind")
		return
	case f.Age != "" && f.Age != "fresh" && f.Age != "stale":
		unprocessable(w, "age", "fresh or stale")
		return
	}
	list, total, err := a.Store.Entries(r.Context(), f)
	if err != nil {
		a.fail(w, "knowledge", err)
		return
	}
	today, err := a.Store.Usage(r.Context(), a.Now().In(a.Zone).Format("2006-01-02"))
	if err != nil {
		a.fail(w, "knowledge", err)
		return
	}
	items := []entryView{}
	for _, e := range list {
		items = append(items, viewEntry(e))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": items, "total": total,
		"today": map[string]int{"answered": today.Answered, "learned": today.Learned, "refreshed": today.Refreshed}})
}

// loadEntry reads the {id} of a knowledge route.
func (a *API) loadEntry(w http.ResponseWriter, r *http.Request) (bank.Entry, bool) {
	id, ok := person(w, r)
	if !ok {
		return bank.Entry{}, false
	}
	e, err := a.Store.Entry(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		panelapi.Fail(w, http.StatusNotFound, "not_found")
		return e, false
	case err != nil:
		a.fail(w, "entry", err)
		return e, false
	}
	return e, true
}

func replyEntry(w http.ResponseWriter, e bank.Entry) {
	panelapi.Reply(w, http.StatusOK, entryDetail{viewEntry(e), panelapi.List(e.History)})
}

func (a *API) entry(w http.ResponseWriter, r *http.Request) {
	if e, ok := a.loadEntry(w, r); ok {
		replyEntry(w, e)
	}
}

type entryChange struct {
	Answer      *string   `json:"answer"`
	Verdict     *string   `json:"verdict"`
	CorrectText *string   `json:"correct_text"`
	Locked      *bool     `json:"locked"`
	Topic       *string   `json:"topic"`
	Keywords    *[]string `json:"keywords"`
}

// maxTopic, maxKeywords and maxKeyword bound what an entry is found by.
const (
	maxTopic    = 200
	maxKeywords = 12
	maxKeyword  = 40
)

// foundBy lays the topic and keywords of a change over next; the field is named
// when it cannot be.
func (c entryChange) foundBy(next *bank.Entry) (string, string) {
	if c.Topic != nil {
		next.Topic = strings.TrimSpace(*c.Topic)
		if utf8.RuneCountInString(next.Topic) > maxTopic {
			return "topic", "at most 200 characters"
		}
	}
	if c.Keywords == nil {
		return "", ""
	}
	words := []string{}
	for _, k := range *c.Keywords {
		if k = bank.Key(k); utf8.RuneCountInString(k) > maxKeyword {
			return "keywords", "at most 40 characters each"
		}
		if k != "" && !slices.Contains(words, k) {
			words = append(words, k)
		}
	}
	if len(words) > maxKeywords {
		return "keywords", "at most 12"
	}
	next.Keywords = words
	return "", ""
}

// claim lays the verdict of a change and the right text over next.
func (c entryChange) claim(next *bank.Entry, e bank.Entry) (string, string) {
	if c.Verdict != nil {
		next.Verdict = *c.Verdict
		if e.Kind != bank.KindClaim || !slices.Contains(bank.Verdicts(), next.Verdict) {
			return "verdict", "only a claim has a verdict, one of the listed ones"
		}
	}
	if c.CorrectText != nil {
		next.CorrectText = strings.TrimSpace(*c.CorrectText)
		if utf8.RuneCountInString(next.CorrectText) > 1500 {
			return "correct_text", "at most 1500 characters"
		}
	}
	return "", ""
}

// apply lays an operator's correction over an entry; the field is named when
// it cannot be.
func (c entryChange) apply(e bank.Entry) (bank.Entry, string, string) {
	next := e
	if c.Answer != nil {
		next.Answer = strings.TrimSpace(*c.Answer)
		if n := utf8.RuneCountInString(next.Answer); n < 1 || n > 1500 {
			return e, "answer", "1 to 1500 characters"
		}
	}
	if field, reason := c.claim(&next, e); field != "" {
		return e, field, reason
	}
	if c.Locked != nil {
		next.Locked = *c.Locked
	}
	// What was shown before and its longer part no longer say what the entry does.
	if next.Answer != e.Answer || next.Verdict != e.Verdict || next.CorrectText != e.CorrectText {
		next.Shown, next.More = "", ""
	}
	field, reason := c.foundBy(&next)
	if field != "" {
		return e, field, reason
	}
	return next, "", ""
}

func (a *API) putEntry(w http.ResponseWriter, r *http.Request) {
	e, ok := a.loadEntry(w, r)
	if !ok {
		return
	}
	var change entryChange
	if !panelapi.Decode(w, r, &change) {
		return
	}
	next, field, reason := change.apply(e)
	if field != "" {
		unprocessable(w, field, reason)
		return
	}
	locked := next.Locked
	next = e.Update(next, a.Now())
	next.Locked, next.CheckedAt = locked, e.CheckedAt
	if _, err := a.Store.SaveEntry(r.Context(), next); err != nil {
		a.fail(w, "save entry", err)
		return
	}
	a.Log.Info("knowledge changed", "by", panelapi.From[int64](r), "entry", e.ID)
	replyEntry(w, next)
}

func (a *API) deleteEntry(w http.ResponseWriter, r *http.Request) {
	e, ok := a.loadEntry(w, r)
	if !ok {
		return
	}
	if err := a.Store.DeleteEntry(r.Context(), e.ID); err != nil {
		a.fail(w, "delete entry", err)
		return
	}
	a.Log.Info("knowledge deleted", "by", panelapi.From[int64](r), "entry", e.ID)
	panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) refreshEntry(w http.ResponseWriter, r *http.Request) {
	e, ok := a.loadEntry(w, r)
	if !ok {
		return
	}
	if a.Bank == nil {
		panelapi.Fail(w, http.StatusBadGateway, "search_not_configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	next, err := a.Bank.Refresh(ctx, e)
	var model *llm.Error
	switch {
	case errors.Is(err, bank.ErrLocked):
		panelapi.Fail(w, http.StatusConflict, "locked")
	case errors.As(err, &model):
		panelapi.Fail(w, http.StatusBadGateway, "model_"+model.Class)
	case errors.Is(err, bank.ErrNoSources):
		panelapi.Fail(w, http.StatusBadGateway, "search_no_sources")
	case err != nil:
		a.Log.Info("refresh failed", "err", err)
		panelapi.Fail(w, http.StatusBadGateway, "search_failed")
	default:
		replyEntry(w, next)
	}
}
