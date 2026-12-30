package broadcast

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Post is one message of a Feed: what is sent, its options and how far it got.
type Post struct {
	ID int64
	// Kind is what is sent: text, copy, forward or code.
	Kind string
	// Text is the message for a text broadcast and a short preview of the
	// source for copy/forward (the product's title for a code).
	Text            string
	ButtonTitle     string
	ButtonURL       string
	AutoDeleteAfter time.Duration
	// Pin pins the (first) message in each recipient's chat.
	Pin bool
	// ParseHTML sends a text broadcast as HTML instead of plain text.
	ParseHTML bool

	// Audience and Key are kept by a segmented Feed: who it is for, and the
	// request that made it, so a repeated one makes nothing new.
	Audience, Key string
	// Unknown counts sends whose outcome is not known, in a segmented Feed.
	Unknown int

	// SrcChatID and SrcMessageID name the admin's message for copy/forward.
	SrcChatID, SrcMessageID int64
	// CodeID names the product's item of a code broadcast and CodeSlug is its
	// public name, empty once it is deleted.
	CodeID, CodeSlug string

	Status     string
	CreatedBy  int64
	CreatedAt  time.Time
	StartedAt  time.Time
	FinishedAt time.Time

	Total, Sent, Failed, Blocked int
	// Cursor is the last recipient taken: everyone up to it was tried once.
	Cursor int64

	// DeleteRequestedAt is when an admin asked to delete every sent message.
	DeleteRequestedAt time.Time
	// LimitedUntil is set while the loop waits out a 429.
	LimitedUntil time.Time
	LastError    string
	// NotifyChat/NotifyMessage is the Telegram message kept up to date with
	// the progress.
	NotifyChat, NotifyMessage int64

	// Messages is how many sent messages are recorded; Deleted how many of
	// those are already deleted.
	Messages, Deleted int
}

// The kinds of a Post.
const (
	KindText    = "text"
	KindCopy    = "copy"
	KindForward = "forward"
	KindCode    = "code"
)

// The statuses of a Post. Awaiting is a copy/forward draft waiting for the
// admin to send the message to the bot; Ready has it and waits for a go.
const (
	PostAwaiting  = "awaiting"
	PostReady     = "ready"
	PostQueued    = "queued"
	PostRunning   = string(Running)
	PostPaused    = string(Paused)
	PostDone      = string(Done)
	PostCancelled = string(Cancelled)
	PostFailed    = "failed"
)

// DraftTTL is how long a draft waits for the admin's message before it stops
// swallowing what they type.
const DraftTTL = 10 * time.Minute

// MaxAutoDelete is the longest timer: Telegram deletes nothing older.
const MaxAutoDelete = 48 * time.Hour

// Open reports whether the post still has work for the loop.
func (p Post) Open() bool { return p.Status == PostQueued || p.Status == PostRunning }

// Draft reports whether the post is still being prepared.
func (p Post) Draft() bool { return p.Status == PostAwaiting || p.Status == PostReady }

func kindKnown(k string) bool {
	return k == KindText || k == KindCopy || k == KindForward || k == KindCode
}

// copied reports whether the post sends a message the admin gave the bot.
func (p Post) copied() bool { return p.Kind == KindCopy || p.Kind == KindForward }

// refusal is why a new post is not acceptable, "" when it is.
func (p Post) refusal() string {
	switch {
	case !kindKnown(p.Kind):
		return fmt.Sprintf("unknown broadcast kind %q", p.Kind)
	case p.Status != PostQueued && p.Status != PostAwaiting && p.Status != PostReady:
		return fmt.Sprintf("a new broadcast cannot start as %q", p.Status)
	case utf8.RuneCountInString(p.Text) > MaxText:
		return fmt.Sprintf("broadcast text must be at most %d characters", MaxText)
	case p.Kind == KindText && p.Text == "":
		return fmt.Sprintf("broadcast text must be 1 to %d characters", MaxText)
	case p.CreatedBy == 0:
		return "a broadcast needs a creator"
	}
	if why := p.sourceRefusal(); why != "" {
		return why
	}
	return p.optionRefusal()
}

// sourceRefusal is why what the post sends does not fit its kind.
func (p Post) sourceRefusal() string {
	switch {
	case p.Kind == KindCode && p.CodeID == "":
		return "a code broadcast needs a code"
	case p.copied() && p.Status != PostAwaiting && (p.SrcChatID == 0 || p.SrcMessageID == 0):
		return "a copy or forward needs the message to send"
	case p.Kind == KindText && (p.SrcChatID != 0 || p.SrcMessageID != 0 || p.CodeID != ""):
		return "a text broadcast carries no source"
	case p.Status == PostAwaiting && !p.copied():
		return "only a copy or forward waits for a message"
	}
	return ""
}

// optionRefusal is why the button or the timer is not acceptable.
func (p Post) optionRefusal() string {
	switch {
	case (p.ButtonTitle == "") != (p.ButtonURL == ""):
		return "a button needs both a title and a link"
	case p.ButtonURL != "" && !strings.HasPrefix(p.ButtonURL, "https://") && !strings.HasPrefix(p.ButtonURL, "tg://"):
		return "a button link must start with https:// or tg://"
	case p.Kind == KindForward && p.ButtonURL != "":
		return "a forwarded message cannot carry a button"
	case p.Kind == KindCode && p.ButtonURL != "":
		return "a code broadcast cannot carry a button"
	case p.AutoDeleteAfter < 0 || p.AutoDeleteAfter > MaxAutoDelete:
		return "auto-delete must be between 0 and 48h"
	}
	return ""
}
