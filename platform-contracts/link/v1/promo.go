package linkv1

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Ops of the ad plan (the provider is the promo bot) and of the named invite
// links and their counters (the provider is the ممبر bot).
const (
	// OpPromoPlan asks the promo bot which ad buttons apply to the asker.
	// Body PlanRequest, answer Plan.
	OpPromoPlan = "promo.plan"
	// OpMemberInvite asks the ممبر for a named invite link of a channel it
	// administers. Idempotent by (chat_id, name). Body InviteBody, answer
	// InviteResult.
	OpMemberInvite = "member.invite"
	// OpMemberStats asks the ممبر how many people joined through named links.
	// Body StatsBody, answer StatsResult.
	OpMemberStats = "member.stats"
)

// Limits of the promo ops.
const (
	MaxPlanButtons = 20
	MaxWindows     = 7
	MaxButtonTitle = 64
	MaxButtonURL   = 512
	MaxStatNames   = 200
	MaxInviteName  = 32
	// DayFormat is the layout of a day on the wire.
	DayFormat = "2006-01-02"
)

// Button styles.
const (
	StyleDefault = ""
	StylePrimary = "primary"
	StyleSuccess = "success"
)

// PlanRequest is the body of OpPromoPlan. Rev is the revision the asker holds
// (0: none).
type PlanRequest struct {
	Rev int64 `json:"rev"`
}

// Validate refuses a negative revision.
func (r PlanRequest) Validate() error {
	if r.Rev < 0 {
		return fmt.Errorf("%w: rev must not be negative", ErrBadBody)
	}
	return nil
}

// Window is a daily time window in Tehran time.
type Window struct {
	// Days is a mask: bit i (1<<i) is time.Weekday(i), so Sunday is bit 0. For
	// a window that crosses midnight the bit is that of the day it STARTS.
	Days uint8 `json:"days"`
	// From and To are minutes after midnight, 0..1439. To < From crosses
	// midnight; From == To means the whole day.
	From int `json:"from"`
	To   int `json:"to"`
}

// Validate refuses an empty day mask, a day bit past Saturday or a minute
// outside the day.
func (w Window) Validate() error {
	switch {
	case w.Days == 0 || w.Days > 0x7f:
		return fmt.Errorf("%w: window days must be a mask of 1..127", ErrBadBody)
	case w.From < 0 || w.From > 1439 || w.To < 0 || w.To > 1439:
		return fmt.Errorf("%w: window minutes must be 0..1439", ErrBadBody)
	}
	return nil
}

// PlanButton is one join button, already resolved for the asker.
type PlanButton struct {
	ID     int64  `json:"id"`
	ChatID int64  `json:"chat_id"` // 0 when the ad is a plain link with no chat behind it
	Title  string `json:"title"`
	URL    string `json:"url"`
	Style  string `json:"style"`
	// Mandatory: the asker must check the user is in ChatID, like a lock.
	Mandatory bool     `json:"mandatory"`
	Priority  int      `json:"priority"`
	Windows   []Window `json:"windows"`
	StartsAt  int64    `json:"starts_at"` // unix ms, 0 = none
	EndsAt    int64    `json:"ends_at"`   // unix ms, 0 = none
}

// Validate refuses a button a client could not show or check safely.
func (b PlanButton) Validate() error {
	if err := b.validateShape(); err != nil {
		return err
	}
	if len(b.Windows) > MaxWindows {
		return fmt.Errorf("%w: more than %d windows", ErrBadBody, MaxWindows)
	}
	for _, w := range b.Windows {
		if err := w.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (b PlanButton) validateShape() error {
	n := utf8.RuneCountInString(b.Title)
	switch {
	case b.ID <= 0:
		return fmt.Errorf("%w: button id must be positive", ErrBadBody)
	case b.ChatID > 0:
		return fmt.Errorf("%w: button chat_id must be a chat (negative) or 0", ErrBadBody)
	case b.Mandatory && b.ChatID == 0:
		return fmt.Errorf("%w: a mandatory button needs a chat to check", ErrBadBody)
	case n == 0 || n > MaxButtonTitle || strings.TrimSpace(b.Title) == "":
		return fmt.Errorf("%w: button title must be 1..%d characters", ErrBadBody, MaxButtonTitle)
	case !validButtonURL(b.URL):
		return fmt.Errorf("%w: button url must be https://t.me/ or tg://", ErrBadBody)
	case b.Style != StyleDefault && b.Style != StylePrimary && b.Style != StyleSuccess:
		return fmt.Errorf("%w: unknown button style", ErrBadBody)
	case b.StartsAt < 0 || b.EndsAt < 0 || (b.StartsAt > 0 && b.EndsAt > 0 && b.EndsAt <= b.StartsAt):
		return fmt.Errorf("%w: button dates are not a range", ErrBadBody)
	}
	return nil
}

func validButtonURL(u string) bool {
	if len(u) > MaxButtonURL || strings.ContainsAny(u, " \t\r\n") {
		return false
	}
	return strings.HasPrefix(u, "https://t.me/") && len(u) > len("https://t.me/") ||
		strings.HasPrefix(u, "tg://") && len(u) > len("tg://")
}

// Plan answers OpPromoPlan.
type Plan struct {
	Rev int64 `json:"rev"`
	// Unchanged answers "you already hold Rev": no Buttons follow, and the
	// asker keeps its stored buttons.
	Unchanged bool `json:"unchanged"`
	// ValidUntil is unix ms: the asker drops the plan after it unless it pulls
	// again. Set on every successful answer, Unchanged included.
	ValidUntil int64        `json:"valid_until"`
	Buttons    []PlanButton `json:"buttons"`
	// MaxButtons is the most buttons of THIS plan the asker may show at once
	// (the ad bot's own setting); 0 means the ad bot sets no cap.
	MaxButtons int `json:"max_buttons,omitempty"`
}

// Validate refuses a plan a client could not apply.
func (p Plan) Validate() error {
	switch {
	case p.Rev < 0 || p.ValidUntil < 0:
		return fmt.Errorf("%w: rev and valid_until must not be negative", ErrBadBody)
	case p.Unchanged && len(p.Buttons) > 0:
		return fmt.Errorf("%w: an unchanged plan carries no buttons", ErrBadBody)
	case len(p.Buttons) > MaxPlanButtons:
		return fmt.Errorf("%w: more than %d buttons", ErrBadBody, MaxPlanButtons)
	case p.MaxButtons < 0 || p.MaxButtons > MaxPlanButtons:
		return fmt.Errorf("%w: max_buttons must be 0..%d", ErrBadBody, MaxPlanButtons)
	}
	seen := map[int64]bool{}
	for _, b := range p.Buttons {
		if err := b.Validate(); err != nil {
			return err
		}
		if seen[b.ID] {
			return fmt.Errorf("%w: button id %d twice", ErrBadBody, b.ID)
		}
		seen[b.ID] = true
	}
	return nil
}

var inviteName = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ValidInviteName reports whether s is a link name the ممبر accepts.
func ValidInviteName(s string) bool { return inviteName.MatchString(s) }

// InviteBody is the body of OpMemberInvite.
type InviteBody struct {
	ChatID int64  `json:"chat_id"`
	Name   string `json:"name"` // 1-32 of [a-z0-9_]
}

// Validate refuses a question about something that is not a chat or a name
// Telegram's counters could not carry.
func (b InviteBody) Validate() error {
	switch {
	case b.ChatID >= 0:
		return fmt.Errorf("%w: chat_id must be a chat (negative)", ErrBadBody)
	case !ValidInviteName(b.Name):
		return fmt.Errorf("%w: name must be 1-%d of a-z 0-9 _", ErrBadBody, MaxInviteName)
	}
	return nil
}

// InviteResult answers OpMemberInvite.
type InviteResult struct {
	URL string `json:"url"`
}

// Validate refuses a link that is not an https URL.
func (r InviteResult) Validate() error {
	if !strings.HasPrefix(r.URL, "https://") || len(r.URL) > MaxButtonURL || strings.ContainsAny(r.URL, " \t\r\n") {
		return fmt.Errorf("%w: invite url must be https", ErrBadBody)
	}
	return nil
}

// StatsBody is the body of OpMemberStats.
type StatsBody struct {
	Names   []string `json:"names"` // 1..200 link names
	FromDay string   `json:"from_day"`
}

// Validate refuses an empty or oversized name list and a day that is not a date.
func (b StatsBody) Validate() error {
	if len(b.Names) == 0 || len(b.Names) > MaxStatNames {
		return fmt.Errorf("%w: names must be 1..%d", ErrBadBody, MaxStatNames)
	}
	for _, n := range b.Names {
		if !ValidInviteName(n) {
			return fmt.Errorf("%w: invalid link name", ErrBadBody)
		}
	}
	if _, err := time.Parse(DayFormat, b.FromDay); err != nil {
		return fmt.Errorf("%w: from_day must be YYYY-MM-DD", ErrBadBody)
	}
	return nil
}

// StatRow is one link's counters on one UTC day.
type StatRow struct {
	Name   string `json:"name"`
	Day    string `json:"day"`
	Joined int    `json:"joined"`
	Left   int    `json:"left"`
}

// Validate refuses a row that is not a name, a date and counts.
func (r StatRow) Validate() error {
	if _, err := time.Parse(DayFormat, r.Day); err != nil || !ValidInviteName(r.Name) || r.Joined < 0 || r.Left < 0 {
		return fmt.Errorf("%w: bad stat row", ErrBadBody)
	}
	return nil
}

// StatsResult answers OpMemberStats.
type StatsResult struct {
	Rows []StatRow `json:"rows"`
}

// Validate checks every row.
func (r StatsResult) Validate() error {
	for _, row := range r.Rows {
		if err := row.Validate(); err != nil {
			return err
		}
	}
	return nil
}
