package broadcast

import "time"

// What the panel reads and sends about a Feed.

// View is one broadcast as the panel reads it.
type View struct {
	ID                int64      `json:"id"`
	Kind              string     `json:"kind"`
	Text              string     `json:"text"`
	ButtonTitle       string     `json:"button_title"`
	ButtonURL         string     `json:"button_url"`
	AutoDeleteMinutes int        `json:"auto_delete_minutes"`
	Pin               bool       `json:"pin"`
	ParseHTML         bool       `json:"parse_html"`
	CodeSlug          string     `json:"code_slug"`
	Status            string     `json:"status"`
	CreatedBy         int64      `json:"created_by"`
	CreatedAt         time.Time  `json:"created_at"`
	StartedAt         *time.Time `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	Total             int        `json:"total"`
	Sent              int        `json:"sent"`
	Failed            int        `json:"failed"`
	Blocked           int        `json:"blocked"`
	Audience          string     `json:"audience,omitempty"`
	Unknown           int        `json:"unknown,omitempty"`
	// Live status: when Telegram is rate-limiting the run, the error that
	// stopped it, and how far deletion has got.
	LimitedUntil      *time.Time `json:"limited_until"`
	LastError         string     `json:"last_error"`
	Messages          int        `json:"messages"`
	Deleted           int        `json:"deleted"`
	DeleteRequestedAt *time.Time `json:"delete_requested_at"`
}

// ViewOf is a post as the panel reads it.
func ViewOf(p Post) View {
	v := View{
		ID: p.ID, Kind: p.Kind, Text: p.Text, ButtonTitle: p.ButtonTitle, ButtonURL: p.ButtonURL,
		AutoDeleteMinutes: int(p.AutoDeleteAfter / time.Minute), Pin: p.Pin, ParseHTML: p.ParseHTML,
		CodeSlug: p.CodeSlug, Status: p.Status, CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt,
		Total: p.Total, Sent: p.Sent, Failed: p.Failed, Blocked: p.Blocked,
		Audience: p.Audience, Unknown: p.Unknown,
		LastError: p.LastError, Messages: p.Messages, Deleted: p.Deleted,
		StartedAt: timeOrNil(p.StartedAt), FinishedAt: timeOrNil(p.FinishedAt),
		DeleteRequestedAt: timeOrNil(p.DeleteRequestedAt),
	}
	if v.Kind == "" {
		v.Kind = KindText
	}
	// a wait that is over is not shown
	if p.Status == PostRunning {
		v.LimitedUntil = timeOrNil(p.LimitedUntil)
	}
	return v
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// CreateBody is POST /api/broadcasts. Kind is "text" (the default) or "code".
type CreateBody struct {
	Kind              string `json:"kind"`
	Text              string `json:"text"`
	Code              string `json:"code"`
	ButtonTitle       string `json:"button_title"`
	ButtonURL         string `json:"button_url"`
	AutoDeleteMinutes int    `json:"auto_delete_minutes"`
	Pin               bool   `json:"pin"`
	ParseHTML         bool   `json:"parse_html"`
	// Audience and Key are kept by a segmented Feed and ignored otherwise.
	Audience string `json:"audience,omitempty"`
	Key      string `json:"key,omitempty"`
}

// DraftBody is POST /api/broadcasts/draft.
type DraftBody struct {
	Kind              string `json:"kind"`
	ButtonTitle       string `json:"button_title"`
	ButtonURL         string `json:"button_url"`
	AutoDeleteMinutes int    `json:"auto_delete_minutes"`
	Pin               bool   `json:"pin"`
}
