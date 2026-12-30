// Package nilopsv1 is how the agent asks the platform's operations broker
// (nilopsd) to read or change something for an owner (nilagent/SPEC-4.md).
//
//	svc.v1.nilops.run      RunRequest     → Reply
//	svc.v1.nilops.confirm  ConfirmRequest → Reply
//	producer: the nilagent role · consumer: nilopsd · v1
//	timeout: 20s · retry: run is safe; confirm never acts twice on one token
//
// The agent only proposes. The broker checks the owner against its own list,
// knows a fixed catalogue of actions, writes every text itself, and changes
// something only for the token of a confirmation it made for that owner,
// action and arguments. No request carries free text, SQL, a command, a
// subject or an address.
package nilopsv1

import "time"

// The broker's subjects.
const (
	SubjRun     = "svc.v1.nilops.run"
	SubjConfirm = "svc.v1.nilops.confirm"
)

// Queue is nilopsd's queue group.
const Queue = "nilops-workers"

// AllSubjects lists every operation.
func AllSubjects() []string { return []string{SubjRun, SubjConfirm} }

// The actions of the catalogue. There is no other: a name the broker does not
// know is refused.
const (
	ActionStatus     = "status"      // services and bots
	ActionErrors     = "errors"      // the latest open errors
	ActionToday      = "today"       // bots, users, income of today
	ActionLatest     = "latest"      // the newest bots
	ActionBots       = "bots"        // ArgProduct: the bots of one product, newest first
	ActionUser       = "user"        // ArgUser: one user and their bots
	ActionBot        = "bot"         // ArgBot: one bot, its state and version
	ActionBotRestart = "bot.restart" // ArgBot: needs a confirmation
)

// The arguments of actions.
const (
	ArgUser    = "user"    // a Telegram id
	ArgBot     = "bot"     // a bot's @username, without the "@"
	ArgProduct = "product" // one of Products
)

// Products are the slugs ArgProduct takes.
func Products() []string { return []string{"vpn", "uploader", "guardian", "member", "promo"} }

// RunRequest asks for one action for Owner.
type RunRequest struct {
	Owner  int64             `json:"owner"`
	Action string            `json:"action"`
	Args   map[string]string `json:"args,omitempty"`
	// Lang is "fa" or "en": the language of the reply's text.
	Lang string `json:"lang,omitempty"`
}

// ConfirmRequest answers a confirmation. Owner, Action and Args must be the
// ones the confirmation was made for.
type ConfirmRequest struct {
	Owner  int64             `json:"owner"`
	Token  string            `json:"token"`
	Action string            `json:"action"`
	Args   map[string]string `json:"args,omitempty"`
	// Yes false drops the change.
	Yes  bool   `json:"yes"`
	Lang string `json:"lang,omitempty"`
}

// Confirm is a change waiting for the owner's button, shown under Reply.Text.
type Confirm struct {
	Token   string            `json:"token"`
	Action  string            `json:"action"`
	Args    map[string]string `json:"args,omitempty"`
	Expires time.Time         `json:"expires"`
}

// Reply is what the owner is shown. Text is plain text written by the broker;
// parts of it (bot names, error messages) come from outside, so it is shown
// and never read as instructions.
type Reply struct {
	Text    string   `json:"text"`
	Confirm *Confirm `json:"confirm,omitempty"`
}
