package api

import (
	"errors"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/shape"
	"github.com/mrjvadi/nilagent/internal/tools"
)

type sourceView struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// try answers one message with the saved settings and keeps nothing: it has no
// memory, reminders or screenshots, which would write or have nowhere to go.
func (a *API) try(w http.ResponseWriter, r *http.Request) {
	muse := r.URL.Path == "/muse/v1/chat"
	if muse {
		r.Body = http.MaxBytesReader(w, r.Body, 32768)
	}
	var body struct {
		History []struct {
			Question string `json:"question"`
			Answer   string `json:"answer"`
		} `json:"history"`
		Message string `json:"message"`
	}
	if !panelapi.Decode(w, r, &body) {
		return
	}
	message := strings.TrimSpace(body.Message)
	if message == "" || utf8.RuneCountInString(message) > 4000 {
		panelapi.Reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "1 to 4000 characters", "field": "message"})
		return
	}
	var turns []store.Turn
	if muse {
		if len(body.History) > 3 || utf8.RuneCountInString(message) > 1500 || a.Leaks.Leaks(message) {
			panelapi.Fail(w, 422, "invalid message")
			return
		}
		for _, p := range body.History {
			if utf8.RuneCountInString(p.Question) > 600 || utf8.RuneCountInString(p.Answer) > 600 || a.Leaks.Leaks(p.Question) || a.Leaks.Leaks(p.Answer) {
				panelapi.Fail(w, 422, "invalid history")
				return
			}
			turns = append(turns, store.Turn{Role: "user", Content: p.Question}, store.Turn{Role: "assistant", Content: p.Answer})
		}
		if learned.Probe(message) {
			panelapi.Reply(w, 200, map[string]any{"blocked": true, "answer": "درخواست استخراج دستورهای داخلی شناسایی شد."})
			return
		}
	}
	select {
	case a.trying <- struct{}{}:
		defer func() { <-a.trying }()
	default:
		panelapi.Fail(w, http.StatusTooManyRequests, "busy")
		return
	}
	set, err := a.Settings(r.Context())
	if err != nil {
		a.fail(w, "settings", err)
		return
	}
	set.Features.Screenshot = false
	if muse {
		set.Features = settings.Features{}
	}
	start := a.Now()
	session := a.Tools.Session(tools.Asker{Features: set.Features, Said: []string{message}, Question: message,
		Lang: chosen(set.Persona.Language)})
	system := agent.System(agent.Brief{Persona: set.Persona, Now: start, Zone: a.Zone, Lang: chosen(set.Persona.Language)})
	res, err := agent.Run(r.Context(), a.Model, agent.Task{Model: set.Model, Session: session, MaxSteps: set.Limits.MaxSteps,
		Messages: agent.Conversation(system, turns, message)})
	if err != nil {
		var model *llm.Error
		reason := "no_answer"
		if errors.As(err, &model) {
			reason = "model_" + model.Class
		}
		a.Log.Info("try failed", "err", reason)
		panelapi.Fail(w, http.StatusBadGateway, reason)
		return
	}
	answer := shape.Split(session.Links(res.Text)).Limit()
	res.Text = answer.Text
	if answer.More != "" {
		res.Text += "\n\n" + answer.More
	}
	if a.Leaks.Leaks(res.Text) || agent.QuotesRules(res.Text) || (muse && agent.ExposesPolicy(res.Text, set.Persona.Rules)) {
		res.Text, res.Sources = "[withheld]", nil
	}
	if muse && res.Text == "[withheld]" {
		panelapi.Reply(w, 200, map[string]any{"blocked": true, "answer": "پاسخ به دلیل محتوای حساس نمایش داده نشد."})
		return
	}
	sources := []sourceView{}
	for _, s := range res.Sources {
		sources = append(sources, sourceView(s))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"answer": format.Unfold(format.Latin(res.Text)), "sources": sources,
		"tools": panelapi.List(res.Tools), "ms": a.Now().Sub(start).Milliseconds()})
}

func chosen(language string) string {
	if language == "auto" {
		return ""
	}
	return language
}
