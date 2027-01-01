package monitorv1

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
)

// SubjLogin is where the panel reports every sign-in outcome to monitord
// (LAW-MONITOR-02): LoginEvent → LoginRecorded. The panel role alone
// publishes it; monitord alone answers it.
const SubjLogin = "svc.v1.monitor.login"

// Login outcomes.
const (
	LoginSuccess = "success"
	LoginFailure = "failure"
)

// Login methods: how the person came in, or tried to.
const (
	LoginTelegram       = "telegram"     // Telegram Login Widget
	LoginLink           = "link"         // one-time link from the hub bot
	LoginCreatorLink    = "creator_link" // one-time link from CreatorBot
	LoginPassword       = "password"     // enrolled password
	LoginPasswordEnroll = "password_enroll"
	LoginEntry          = "entry" // one-time entry into one bot's panel
)

// Login failure reasons. A fixed list, never free text from the request, so
// nothing a stranger typed can reach the owner's chat.
const (
	LoginReasonUnverified  = "unverified"   // widget signature did not verify
	LoginReasonExpired     = "expired"      // link or widget login too old
	LoginReasonUsed        = "used"         // one-time link already spent
	LoginReasonInvalidLink = "invalid_link" // malformed, tampered or unknown link
	LoginReasonBadPassword = "bad_password" // wrong password or no such account
	LoginReasonUnavailable = "unavailable"  // the auth store did not answer
	LoginReasonRateLimited = "rate_limited" // too many attempts
	LoginReasonWrongBot    = "wrong_bot"    // entry link for another bot, or no longer theirs
	LoginReasonBadRequest  = "bad_request"  // malformed sign-in request
)

var loginMethods = map[string]bool{
	LoginTelegram: true, LoginLink: true, LoginCreatorLink: true,
	LoginPassword: true, LoginPasswordEnroll: true, LoginEntry: true,
}

var loginReasons = map[string]bool{
	LoginReasonUnverified: true, LoginReasonExpired: true, LoginReasonUsed: true,
	LoginReasonInvalidLink: true, LoginReasonBadPassword: true,
	LoginReasonUnavailable: true, LoginReasonRateLimited: true,
	LoginReasonWrongBot: true, LoginReasonBadRequest: true,
}

// LoginEvent is one panel sign-in outcome. It carries no token, password,
// code, hash or link value, ever. TelegramID is the verified person on
// success; on failure it is 0 (unknown) unless Claimed is set, in which case
// it is only the account the attempt named and was not verified. Name and
// Username are set only when verified.
type LoginEvent struct {
	Caller     agentv1.Caller `json:"caller"`
	Outcome    string         `json:"outcome"`
	Method     string         `json:"method"`
	Reason     string         `json:"reason,omitempty"`
	TelegramID int64          `json:"telegram_id,omitempty"`
	Claimed    bool           `json:"claimed,omitempty"`
	Name       string         `json:"name,omitempty"`
	Username   string         `json:"username,omitempty"`
	// Target names what was entered when it is not the whole panel: a bot's
	// public id for the entry method. Never a credential.
	Target string    `json:"target,omitempty"`
	At     time.Time `json:"at"`
}

// LoginRecorded answers a LoginEvent: monitord has it.
type LoginRecorded struct {
	Recorded bool `json:"recorded"`
}

// Validate checks the event's shape. Bounds keep a stranger's input out of
// the stored alert even if the panel is fooled.
func (e LoginEvent) Validate() error {
	if err := e.Caller.Validate(); err != nil {
		return err
	}
	switch e.Outcome {
	case LoginSuccess:
		if e.Reason != "" {
			return fmt.Errorf("monitorv1: a successful login has no reason")
		}
		if e.TelegramID <= 0 || e.Claimed {
			return fmt.Errorf("monitorv1: a successful login names the verified person")
		}
	case LoginFailure:
		if !loginReasons[e.Reason] {
			return fmt.Errorf("monitorv1: unknown login failure reason %q", e.Reason)
		}
		if e.TelegramID < 0 || (e.TelegramID > 0 && !e.Claimed) {
			return fmt.Errorf("monitorv1: a failed login names nobody, or only a claimed account")
		}
		if e.Name != "" || e.Username != "" {
			return fmt.Errorf("monitorv1: a failed login carries no unverified name")
		}
	default:
		return fmt.Errorf("monitorv1: unknown login outcome %q", e.Outcome)
	}
	if !loginMethods[e.Method] {
		return fmt.Errorf("monitorv1: unknown login method %q", e.Method)
	}
	if utf8.RuneCountInString(e.Name) > 64 || utf8.RuneCountInString(e.Username) > 64 ||
		strings.ContainsAny(e.Name+e.Username, "\n\r<>") {
		return fmt.Errorf("monitorv1: login name is too long or not plain")
	}
	if len(e.Target) > 128 || strings.ContainsAny(e.Target, " \t\n\r<>") {
		return fmt.Errorf("monitorv1: login target is too long or not plain")
	}
	if e.At.IsZero() {
		return fmt.Errorf("monitorv1: login time is required")
	}
	return nil
}
