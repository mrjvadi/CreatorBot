package learned

import "time"

// The classes of a message.
const (
	Talk     = "talk"
	Live     = "live"
	Personal = "personal"
	Unsafe   = "unsafe"
)

// Limits of what is kept.
const (
	// MaxAnswers is the most kept for one meaning, More how many are asked for
	// when a person has had most.
	MaxAnswers = 40
	More       = 10
	// Unused entries go, and the whole is bounded.
	Unused  = 90 * 24 * time.Hour
	MaxRows = 20_000
)

// Data is what is kept of one meaning.
type Data struct {
	Answers []string `json:"answers,omitempty"`
	// Steps are the answers to rudeness, harder each time: first, again, last.
	Steps [][]string `json:"steps,omitempty"`
	// Rude is 1 for rudeness, 2 for the heavy kind.
	Rude int `json:"rude,omitempty"`
	// Apology forgives; Reply answers a question too ("yes", "ok").
	Apology bool `json:"apology,omitempty"`
	Reply   bool `json:"reply,omitempty"`
	// Tool and Args answer a live question.
	Tool string `json:"tool,omitempty"`
	Args string `json:"args,omitempty"`
}

// Entry is one learned meaning. Style is the manner or way of answering it was
// learned for, "" for the usual one.
type Entry struct {
	ID            int64
	Class, Intent string
	Style         string
	Data          Data
	Expires       time.Time // zero keeps it while it is used
	Uses          int64
	LastUsed      time.Time
	Created       time.Time
}
