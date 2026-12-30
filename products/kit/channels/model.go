package channels

import "time"

// Channel states.
const (
	StateOK   = "ok"
	StateLost = "lost"
)

// Channel is a chat the bot administers (or did).
type Channel struct {
	ChatID    int64
	Title     string
	Username  string
	State     string
	Reason    string // why it is lost; "" while ok
	IsAdmin   bool
	Rights    Rights
	AddedBy   int64
	LostAt    *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// OK reports whether the bot can serve the channel.
func (c Channel) OK() bool { return c.State == StateOK }

// Observation is what the bot learned about its own standing in a chat.
type Observation struct {
	ChatID   int64
	Title    string
	Username string
	// OK and Reason are the standing (StandingOf).
	OK     bool
	Reason string
	Rights Rights
	// IsAdmin is true for an administrator or creator.
	IsAdmin bool
	// By is the admin who promoted the bot; recorded only when the channel is new.
	By int64
	At time.Time
}

// Outcome says what an Observation changed. At most one of the flags is set:
// each is true exactly once per change, however many observations arrive at
// the same moment.
type Outcome struct {
	Channel   Channel
	Created   bool
	WentLost  bool
	Recovered bool
}

func stateOf(ok bool) string {
	if ok {
		return StateOK
	}
	return StateLost
}
