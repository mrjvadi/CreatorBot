package broadcast

import (
	"net/http"
	"strings"
	"time"
)

// Making a post from the panel.

func (h Panel) create(w http.ResponseWriter, r *http.Request) {
	var c CreateBody
	if !h.Decode(w, r, &c) {
		return
	}
	if c.AutoDeleteMinutes < 0 {
		h.Fail(w, http.StatusBadRequest, "auto-delete cannot be negative")
		return
	}
	post := Post{
		Kind: c.Kind, Text: strings.TrimSpace(c.Text), ButtonTitle: strings.TrimSpace(c.ButtonTitle),
		ButtonURL: strings.TrimSpace(c.ButtonURL), AutoDeleteAfter: time.Duration(c.AutoDeleteMinutes) * time.Minute,
		Pin: c.Pin, ParseHTML: c.ParseHTML, CreatedBy: h.Actor(r), Audience: c.Audience, Key: c.Key,
	}
	if !h.kind(w, r, &post, c.Code) {
		return
	}
	p, err := h.Store.CreateBroadcast(r.Context(), post)
	if err != nil {
		if !h.refused(w, err) {
			h.broken(w, "create broadcast", "could not queue the broadcast", err)
		}
		return
	}
	h.Reply(w, http.StatusCreated, ViewOf(p))
}

// kind completes a new post by its kind, or answers why it cannot be one.
func (h Panel) kind(w http.ResponseWriter, r *http.Request, p *Post, slug string) bool {
	switch {
	case p.Kind == "" || p.Kind == KindText:
		p.Kind = KindText
	case p.Kind == KindCode && h.Item != nil:
		id, title, ok := h.Item(w, r, slug)
		if !ok {
			return false
		}
		p.CodeID, p.Text = id, title
	case p.Kind == KindCopy || p.Kind == KindForward:
		h.Fail(w, http.StatusBadRequest, "copy and forward start as a draft: send the message to the bot first")
		return false
	default:
		h.Fail(w, http.StatusBadRequest, "unknown broadcast kind")
		return false
	}
	return true
}

func (h Panel) draft(w http.ResponseWriter, r *http.Request) {
	var c DraftBody
	if !h.Decode(w, r, &c) {
		return
	}
	if c.Kind != KindCopy && c.Kind != KindForward {
		h.Fail(w, http.StatusBadRequest, "a draft is a copy or a forward")
		return
	}
	if c.AutoDeleteMinutes < 0 {
		h.Fail(w, http.StatusBadRequest, "auto-delete cannot be negative")
		return
	}
	p, err := h.Store.CreateBroadcast(r.Context(), Post{
		Kind: c.Kind, Status: PostAwaiting, Pin: c.Pin,
		ButtonTitle: strings.TrimSpace(c.ButtonTitle), ButtonURL: strings.TrimSpace(c.ButtonURL),
		AutoDeleteAfter: time.Duration(c.AutoDeleteMinutes) * time.Minute, CreatedBy: h.Actor(r),
	})
	if err != nil {
		if !h.refused(w, err) {
			h.readErr(w, "create draft", err)
		}
		return
	}
	h.Reply(w, http.StatusCreated, ViewOf(p))
}
