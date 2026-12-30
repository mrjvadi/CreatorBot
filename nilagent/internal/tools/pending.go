package tools

import (
	"time"

	"github.com/mrjvadi/nilagent/internal/requests"
)

// Action is a change to the asker's own memory or reminders that the model
// asked for after reading other people's text. It is done only when the person
// presses its button.
type Action struct {
	Kind string // "remember", "forget", "remind", "cancel", "fetch", "link", "upload",
	// "unlink", "request" or "unrequest"
	Text string
	ID   int64
	Due  time.Time
	As   string // of a "fetch"
	// Request is the standing request of a "request".
	Request *requests.Request
}

// maxPending bounds the buttons under one answer.
const maxPending = 3

const needsButton = errText("not done: after reading outside content this needs the user's own confirmation; a button is shown under your answer, say so briefly")

// Pending are the changes waiting for the person.
func (s *Session) Pending() []Action {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

// held keeps a change for the person to confirm when the run has read outside
// content, and reports whether it did.
func (s *Session) held(a Action) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tainted {
		return false
	}
	if len(s.pending) < maxPending {
		s.pending = append(s.pending, a)
	}
	return true
}
