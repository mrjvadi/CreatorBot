package memberlink

// member.stays: the promo bot reads, from the ممبر that made them, the stays
// of the people who came in through its named links. The ممبر answers each
// asker about its own links only. A ممبر without the op answers unknown_op.

import (
	"errors"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// OpStays asks for the stays changed after a cursor. Body StaysBody, answer
// StaysResult.
const OpStays = "member.stays"

// MaxStays is the most rows of one answer; it keeps the body under the link
// limit.
const MaxStays = 250

// StaysBody is the body of OpStays.
type StaysBody struct {
	After int64 `json:"after"` // the Next of the last answer; 0: from the start
}

// Stay is one stay through a named link. Times are unix milliseconds.
type Stay struct {
	Name   string `json:"name"`
	User   int64  `json:"user"`
	Joined int64  `json:"joined"`
	Left   int64  `json:"left,omitempty"`
	Approx bool   `json:"approx,omitempty"` // Left is when it was noticed
	InGap  bool   `json:"in_gap,omitempty"` // it happened while the ممبر was out
	Source string `json:"source"`
}

// StaysResult answers OpStays.
type StaysResult struct {
	Rows []Stay `json:"rows"`
	Next int64  `json:"next"`
	More bool   `json:"more,omitempty"`
}

// Validate refuses rows that are not a stay of a person through a link.
func (r StaysResult) Validate() error {
	if len(r.Rows) > MaxStays || r.Next < 0 {
		return errors.New("memberlink: too many stays or a bad cursor")
	}
	for _, s := range r.Rows {
		if !linkv1.ValidInviteName(s.Name) || s.User <= 0 || s.Joined <= 0 || s.Left < 0 || len(s.Source) > 16 {
			return errors.New("memberlink: bad stay")
		}
	}
	return nil
}
