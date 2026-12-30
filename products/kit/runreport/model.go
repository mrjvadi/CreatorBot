package runreport

import (
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Why a run ended.
const (
	EndMembers   = "members"   // the member cap was reached
	EndViewers   = "viewers"   // the viewer cap was reached
	EndTime      = "time"      // the end time came
	EndManual    = "manual"    // switched off by the owner
	EndRemoved   = "removed"   // the button was deleted
	EndRestarted = "restarted" // the owner started a new run
	EndSends     = "sends"     // the number of sends was reached
)

// How a join was learned of.
const (
	SourceLink    = "link"    // chat_member with the invite link
	SourceUpdate  = "update"  // chat_member without one
	SourceCheck   = "check"   // a membership check
	SourceRecheck = "recheck" // after an outage; the true time is unknown
)

// Limits close a run; the first one reached wins. A zero value is no limit.
type Limits struct {
	MaxMembers int        `json:"max_members"`
	MaxViewers int        `json:"max_viewers"`
	StartAt    *time.Time `json:"start_at"`
	EndAt      *time.Time `json:"end_at"`
}

// Validate refuses limits that cannot mean anything.
func (l Limits) Validate() error {
	if l.MaxMembers < 0 || l.MaxViewers < 0 || l.StartAt != nil && l.EndAt != nil && !l.EndAt.After(*l.StartAt) {
		return errors.Join(pgstore.ErrInvalid, errors.New("runreport: bad limits"))
	}
	return nil
}

// Run is one run and its totals.
type Run struct {
	ID      string
	Subject string
	Label   string
	// Detail is what was shown, kept as it was (a channel id, a link).
	Detail      string
	StartedAt   time.Time
	CountedFrom time.Time // nothing before this was recorded
	EndedAt     *time.Time
	EndReason   string
	Limits      Limits
	Viewers     int
	Shows       int64
	Members     int // distinct people who joined after seeing the button
	Shared      bool
	LastOKAt    time.Time
	Lost        int // events that could not be written (see Store.Lost)
	LostAt      *time.Time
}

// Gap is an outage: the numbers are good only up to ValidUntil until the
// re-check after ReturnedAt is finished (ClosedAt).
type Gap struct {
	ID         int64      `json:"-"`
	ValidUntil time.Time  `json:"valid_until"`
	FoundAt    time.Time  `json:"found_at"`
	ByUser     int64      `json:"by_user,omitempty"`
	ReturnedAt *time.Time `json:"returned_at"`
	ClosedAt   *time.Time `json:"closed_at"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
}

// codeAlphabet has no characters that read alike (0/O, 1/I/L).
const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

const codeLength = 6

// newCode is an unguessable short id.
func newCode() (string, error) {
	var out strings.Builder
	buf := make([]byte, 1)
	for out.Len() < codeLength {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		// Reject the tail so every character is equally likely.
		if int(buf[0]) < 256-256%len(codeAlphabet) {
			out.WriteByte(codeAlphabet[int(buf[0])%len(codeAlphabet)])
		}
	}
	return out.String(), nil
}

// ParseCode reads an id as a person types it.
func ParseCode(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != codeLength {
		return "", false
	}
	for _, r := range s {
		if !strings.ContainsRune(codeAlphabet, r) {
			return "", false
		}
	}
	return s, true
}
