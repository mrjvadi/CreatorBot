package membercheck

import "github.com/mrjvadi/platform-sdk-go/tg"

// Status is how Telegram describes a user's standing in a chat, as it names
// it, plus StatusUnknown for "not asked or not answered".
type Status string

// Statuses.
const (
	StatusCreator       Status = "creator"
	StatusAdministrator Status = "administrator"
	StatusMember        Status = "member"
	StatusRestricted    Status = "restricted"
	StatusLeft          Status = "left"
	StatusKicked        Status = "kicked"
	StatusUnknown       Status = "unknown"
)

// InChat reports whether the status counts as being in the chat. A muted
// (restricted) member is still in.
func (s Status) InChat() bool {
	switch s {
	case StatusCreator, StatusAdministrator, StatusMember, StatusRestricted:
		return true
	}
	return false
}

// Verdict is the three-way answer.
type Verdict int

// Verdicts. The zero value is Unknown, so a forgotten field never lets
// anyone in.
const (
	Unknown Verdict = iota
	In
	Out
)

// String names the verdict for logs.
func (v Verdict) String() string {
	switch v {
	case In:
		return "in"
	case Out:
		return "out"
	}
	return "unknown"
}

// MapStatus turns Telegram's answer into a Status. A restricted user who is
// not a member any more is Left: restricted counts as in, which would be
// wrong for them. ok is false for a status this package does not know, which
// must be treated as Unknown, never guessed.
func MapStatus(cm tg.ChatMember) (Status, bool) {
	switch s := Status(cm.Status); s {
	case StatusCreator, StatusAdministrator, StatusMember, StatusLeft, StatusKicked:
		return s, true
	case StatusRestricted:
		if cm.IsMember != nil && !*cm.IsMember {
			return StatusLeft, true
		}
		return StatusRestricted, true
	}
	return "", false
}
