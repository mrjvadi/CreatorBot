// Package memberv1 is how a service asks whether a Telegram user is in a chat
// it cannot look into itself.
//
// Telegram lets a bot see a chat's members only if the bot is in that chat —
// for channels, only if it is an administrator. A rented product's bot is not,
// and must not be, an admin in the channels the platform's ads system sells
// locks for: those belong to the platform's customers, and the platform's own
// member-bot is the one they have admitted. So the product asks the member-bot
// and the member-bot answers.
//
// This is the same job the old uploader's "bot-type lock" did by handing the
// product a second bot token. Handing a token to an image that runs on a
// shared server is what this contract exists to avoid: the product gets an
// answer, never a credential.
package memberv1

import (
	"fmt"
	"strings"
	"time"
)

// Subjects.
const (
	// SubjCheck — query. Is this user in this chat?
	// producer: any product or service · consumer: member-bot · timeout: 3s · retry: safe
	SubjCheck = "svc.v1.member.check"

	// SubjStanding — query. Is any pool bot an administrator of this chat with
	// the right to invite users, i.e. can the member-bot count joins there?
	// producer: ads · consumer: member-bot · timeout: 3s · retry: safe
	SubjStanding = "svc.v1.member.standing"

	// SubjSuggest — query. Which pool bots is it best to ask an advertiser to
	// add to a channel: the ones under the least load.
	// producer: ads · consumer: member-bot · timeout: 3s · retry: safe
	SubjSuggest = "svc.v1.member.suggest"

	// SubjStandingChanged — event. A pool bot gained or lost administrator
	// rights in a chat and the chat's coverage changed. The member-bot sends it
	// as a request and keeps it until the reader confirms (retry: safe); an
	// older one publishes it once.
	// producer: member-bot · consumer: ads
	SubjStandingChanged = "evt.v1.member.standing.changed"

	// SubjAdminPool — query. The operator's view of the pool: one row per bot.
	// Carries no token, ever.
	// producer: panel · consumer: member-bot · timeout: 3s · retry: safe
	SubjAdminPool = "svc.v1.member.admin.pool"

	// SubjQueue is the member-bot's queue group.
	SubjQueue = "member-workers"
)

// CheckRequest asks about one user in one chat.
type CheckRequest struct {
	// Caller identifies who is asking, for logs and rate limits. A product
	// passes its instance id.
	Caller string `json:"caller"`

	ChatID     int64 `json:"chat_id"`
	TelegramID int64 `json:"telegram_id"`

	// NotBefore, when set, refuses an answer Telegram gave earlier than this:
	// the member-bot asks again instead of using its cache. An older one
	// ignores it, so the caller still checks CheckedAt.
	NotBefore *time.Time `json:"not_before,omitempty"`
}

// Validate checks the request.
func (r CheckRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case r.ChatID == 0:
		return fmt.Errorf("memberv1: chat id is required")
	case r.TelegramID == 0:
		return fmt.Errorf("memberv1: telegram id is required")
	}
	return nil
}

// Status is how Telegram describes a user's relationship to a chat.
type Status string

// Statuses, as Telegram names them. Member, Administrator and Creator count as
// "in the chat"; the rest do not. Restricted is a member who has been muted —
// still in the chat, and the ads system may or may not want to count them;
// that decision is the caller's, which is why the raw status is returned
// alongside the verdict.
const (
	StatusCreator       Status = "creator"
	StatusAdministrator Status = "administrator"
	StatusMember        Status = "member"
	StatusRestricted    Status = "restricted"
	StatusLeft          Status = "left"
	StatusKicked        Status = "kicked"
	StatusUnknown       Status = "unknown"
)

// CheckReply is the answer.
type CheckReply struct {
	// Member is the verdict: in the chat, by the member-bot's rule.
	Member bool `json:"member"`

	// Status is what Telegram said, for callers whose rule differs.
	Status Status `json:"status"`

	// CheckedAt is when the member-bot asked Telegram. A caller that caches
	// answers uses this, not its own clock, to decide how old one is.
	CheckedAt time.Time `json:"checked_at"`

	// Unverifiable is set when the member-bot could not ask: it is not in that
	// chat, or Telegram refused. The verdict is then false, but the caller may
	// want to say "try again later" rather than "join first".
	Unverifiable bool `json:"unverifiable,omitempty"`
}

// InChat reports whether a status counts as being in the chat. Restricted
// counts: a muted member is still a member.
func (s Status) InChat() bool {
	switch s {
	case StatusCreator, StatusAdministrator, StatusMember, StatusRestricted:
		return true
	}
	return false
}
