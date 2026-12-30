package creatorv1

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
)

// This file adds the customer's «تعویض ربات» to creator's API, additively
// (PC-01): the owner of a running bot gives it another Telegram bot token
// (a new bot, or the same bot after a revoke) without losing users, codes or
// files, because the instance, its data directory and its database rows stay.
//
// Metadata (PC-05) for both subjects:
//
//	kind: SubjInstanceToken is a query; SubjInstanceTokenSet a command ·
//	      request/reply · version: v1
//	producer: the panel role ONLY. A token pasted into a Telegram chat stays
//	          in that chat's history, so the creator bot does not hold either
//	          subject; no product and no other bot holds them.
//	consumer: creator
//	authorization: Caller HMAC (service id + key); User is the person, and
//	               creator answers only for an instance that person owns
//	               (ReasonNotOwner, code not_found)
//	timeout: 5s. SubjInstanceTokenSet only records intent and answers at
//	         once with InFlight set; creator's runner makes the change and the
//	         customer watches it by asking SubjInstanceToken again.
//	retry: the query is safe. The command carries Key; a repeat with the same
//	       Key (same user and instance) changes nothing more and answers the
//	       current state.
//	correlation: TokenSwap.ID, which is also the suffix of the key creator
//	             sends the agent ("ts:<id>").
//
// The token is a secret. It is in SetInstanceToken.Token on the wire to
// creator and nowhere else in this contract: no reply, error, event or audit
// line carries it, and SetInstanceToken redacts itself when printed or logged.
const (
	// SubjInstanceToken — query. The bot the instance serves now, the change
	// in flight (if any) and the last one that ended. InstanceRequest (User
	// required) → InstanceToken.
	SubjInstanceToken = "svc.v1.creator.instance.token"

	// SubjInstanceTokenSet — command. Records the change and answers with it
	// in flight. SetInstanceToken → InstanceToken.
	SubjInstanceTokenSet = "svc.v1.creator.instance.token.set"
)

// SettingBotToken is the key under which a bot-renting product's settings
// carry the Telegram token (PRODUCT_SETTINGS). Creator replaces this key and
// keeps every other.
const SettingBotToken = "bot_token"

// Reasons of a refused SubjInstanceTokenSet (errors/v1 Details["reason"]).
// ReasonNotOwner (versions.go), ReasonInstanceNotRunning (rollout.go),
// ReasonBotAlreadyActive (creator.go: the new bot already serves another
// instance or has a purchase in flight) and ReasonChangeInProgress
// (versions.go: a release change is running) also apply.
const (
	// ReasonBadToken — invalid_argument. The token is not shaped like one, or
	// the username does not belong with it.
	ReasonBadToken = "bad_token"

	// ReasonSwapInProgress — failed_precondition. A token change of this bot
	// is already running.
	ReasonSwapInProgress = "swap_in_progress"

	// ReasonSwapLimit — failed_precondition. The bot already changed token the
	// maximum number of times in the last 24 hours.
	ReasonSwapLimit = "swap_limit"

	// ReasonSwapUnavailable — failed_precondition. The instance has no server
	// yet, or its stored settings cannot be read.
	ReasonSwapUnavailable = "swap_unavailable"
)

// TokenSwapState is where a change is. A consumer treats a state it does not
// know as "swapping".
type TokenSwapState string

const (
	// TokenSwapping — recorded, being carried out (Phase says how far).
	TokenSwapping TokenSwapState = "swapping"
	// TokenDone — the new token runs and stayed healthy; the instance's bot
	// is now ToUsername.
	TokenDone TokenSwapState = "done"
	// TokenRolledBack — the new container did not come up healthy; the old
	// token runs again, healthy. The bot is as before. Reason says how.
	TokenRolledBack TokenSwapState = "rolled_back"
	// TokenFailed — neither could be confirmed healthy (or the server stayed
	// silent past the deadline). The old token is still the stored one and
	// the instance needs an operator. Reason says how.
	TokenFailed TokenSwapState = "failed"
)

// TokenSwap is one change, as its owner sees it. It never carries a token.
type TokenSwap struct {
	ID           string         `json:"id"`
	State        TokenSwapState `json:"state"`
	Phase        string         `json:"phase,omitempty"`  // the agent's live word while swapping
	Reason       string         `json:"reason,omitempty"` // why it ended badly (agent vocabulary)
	FromUsername string         `json:"from_username"`
	ToUsername   string         `json:"to_username"`
	StartedAt    time.Time      `json:"started_at"`
	FinishedAt   time.Time      `json:"finished_at,omitempty"`
}

// InstanceToken is the answer to both subjects.
type InstanceToken struct {
	Instance string `json:"instance"`
	// Username is the bot the instance serves now (without @).
	Username string `json:"username"`

	// InFlight is the change being made, nil when none. Last is the most
	// recent change that ended, nil when the instance has none.
	InFlight *TokenSwap `json:"in_flight,omitempty"`
	Last     *TokenSwap `json:"last,omitempty"`

	// ChangesUsed is how many changes the instance had in the last 24 hours;
	// ChangesLimit the most it may have.
	ChangesUsed  int `json:"changes_used"`
	ChangesLimit int `json:"changes_limit"`
}

// SetInstanceToken asks to run a bot under another Telegram token.
type SetInstanceToken struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`

	// Token is the new bot's token. SECRET: see the file comment.
	Token string `json:"token"`

	// Username is the new bot's @username (without @) as Telegram's getMe
	// said it. The panel checks the token with Telegram before asking,
	// exactly as it does for a purchase; creator's one-bot rule works on it.
	Username string `json:"username"`

	// Key makes the change idempotent (see the file comment).
	Key string `json:"key"`
}

var (
	tokenShape    = regexp.MustCompile(`^[0-9]{5,}:[A-Za-z0-9_-]{30,}$`)
	usernameShape = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,63}$`)
)

// LooksLikeBotToken checks a token's shape without a network call.
func LooksLikeBotToken(s string) bool {
	return len(s) <= 128 && tokenShape.MatchString(s)
}

// Validate checks the request's shape. No error it returns contains the
// token.
func (r SetInstanceToken) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Instance == "":
		return fmt.Errorf("creatorv1: instance is required")
	case !LooksLikeBotToken(r.Token):
		return fmt.Errorf("creatorv1: token is not a bot token")
	case !usernameShape.MatchString(strings.TrimPrefix(r.Username, "@")):
		return fmt.Errorf("creatorv1: username is required")
	case r.Key == "" || len(r.Key) > 200:
		return fmt.Errorf("creatorv1: key is required (at most 200 bytes)")
	}
	return nil
}

// String, GoString and LogValue keep the token out of every log line, panic
// message and %v / %+v / %#v print of the request.
func (r SetInstanceToken) String() string {
	return fmt.Sprintf("SetInstanceToken{user=%s instance=%s username=%s token=<redacted>}", r.User, r.Instance, r.Username)
}

// GoString implements fmt.GoStringer.
func (r SetInstanceToken) GoString() string { return r.String() }

// LogValue implements slog.LogValuer.
func (r SetInstanceToken) LogValue() slog.Value {
	return slog.GroupValue(slog.String("user", r.User), slog.String("instance", r.Instance), slog.String("username", r.Username))
}
