package forcejoin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/joinlink"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Kind is what a lock points at.
type Kind string

// Kinds. A link cannot be checked, so it is shown and never blocks.
const (
	KindChat Kind = "chat"
	KindLink Kind = "link"
)

// Mode is whether a lock blocks.
type Mode string

// Modes.
const (
	Mandatory Mode = "mandatory"
	Optional  Mode = "optional"
)

// Why a lock is off.
const (
	OffOwner = ""
	OffCap   = "cap"
)

// MaxTitle is the longest button title, in characters.
const MaxTitle = 64

// Lock is one forced-join entry.
type Lock struct {
	ID       int64
	Kind     Kind
	Mode     Mode
	ChatID   int64 // 0 for a plain link
	Title    string
	URL      string
	Source   joinlink.Source // who provides URL
	Active   bool
	Position int
	// JoinRequest lets a pending join request pass; RequestURL creates one.
	JoinRequest bool
	RequestURL  string
	MemberCap   int // 0: no cap
	CapFrom     time.Time
	OffReason   string
	CreatedBy   int64
	CreatedAt   time.Time
}

// JoinURL is what the join button opens.
func (l Lock) JoinURL() string {
	if l.JoinRequest && l.RequestURL != "" {
		return l.RequestURL
	}
	return l.URL
}

// Blocks reports whether the lock can stop a user.
func (l Lock) Blocks() bool { return l.Active && l.Kind == KindChat && l.Mode == Mandatory }

// Validate refuses what no product may store. Errors match pgstore.ErrInvalid.
func (l Lock) Validate() error {
	why := l.Problem()
	if why == "" {
		return nil
	}
	return errors.Join(pgstore.ErrInvalid, errors.New("forcejoin: "+why))
}

// Problem is what is wrong with l, as a sentence a panel can show or
// translate; "" when nothing is.
func (l Lock) Problem() string {
	if why := l.badTarget(); why != "" {
		return why
	}
	return l.badSettings()
}

// badTarget says what is wrong with what the lock points at.
func (l Lock) badTarget() string {
	switch l.Kind {
	case KindChat:
		if l.ChatID == 0 {
			return "a channel or group lock needs a chat"
		}
	case KindLink:
		if why := l.badLink(); why != "" {
			return why
		}
	default:
		return fmt.Sprintf("unknown lock kind %q", l.Kind)
	}
	if l.Mode != Mandatory && l.Mode != Optional {
		return fmt.Sprintf("unknown lock mode %q", l.Mode)
	}
	return ""
}

func (l Lock) badLink() string {
	switch {
	case l.ChatID != 0:
		return "a link lock has no chat"
	case l.URL == "":
		return "a link lock needs a link"
	case l.Mode != Optional:
		return "a link cannot be checked, so it can only be optional"
	case l.MemberCap != 0:
		return "a link cannot have a member cap"
	}
	return ""
}

func (l Lock) badSettings() string {
	switch {
	case l.MemberCap < 0:
		return "the member cap cannot be negative"
	case l.JoinRequest && (l.Kind != KindChat || l.RequestURL == ""):
		return "only a channel or group with a request link can accept join requests"
	}
	if why := badURL(l.RequestURL); why != "" {
		return why
	}
	if utf8.RuneCountInString(l.Title) > MaxTitle {
		return fmt.Sprintf("the title is longer than %d characters", MaxTitle)
	}
	return badURL(l.URL)
}

// badURL accepts no link, a https:// one or a tg:// one: anything else could
// be a javascript: or file: address on a button.
func badURL(u string) string {
	switch {
	case u == "":
		return ""
	case strings.ContainsAny(u, " \t\r\n"):
		return "the link must not contain spaces"
	case !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "tg://"):
		return "the link must start with https:// or tg://"
	}
	return ""
}

// PublicURL is the t.me link of a public chat, or "".
func PublicURL(username string) string {
	if username == "" {
		return ""
	}
	return "https://t.me/" + username
}

// CapReached reports whether a lock with this cap has had enough joins.
func CapReached(memberCap, joins int) bool { return memberCap > 0 && joins >= memberCap }

// Progress is joins as a fraction of the cap, 0..1; 0 when there is no cap.
func Progress(memberCap, joins int) float64 {
	if memberCap <= 0 {
		return 0
	}
	return min(float64(joins)/float64(memberCap), 1)
}

// ParseRef reads what an owner typed to name a chat: a numeric id, @username
// or a public t.me link. A private invite link names no chat.
func ParseRef(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return s, n != 0
	}
	for _, p := range []string{"https://t.me/", "http://t.me/", "t.me/", "https://telegram.me/"} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			rest, _, _ = strings.Cut(rest, "/")
			rest, _, _ = strings.Cut(rest, "?")
			if strings.HasPrefix(rest, "+") || rest == "joinchat" || rest == "c" {
				return "", false
			}
			s = "@" + rest
			break
		}
	}
	name, ok := strings.CutPrefix(s, "@")
	if !ok || !validUsername(name) {
		return "", false
	}
	return "@" + name, true
}

// validUsername is Telegram's rule: 5-32 of letters, digits and _, not
// starting with a digit.
func validUsername(n string) bool {
	if len(n) < 5 || len(n) > 32 {
		return false
	}
	for i, r := range n {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_'
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}
