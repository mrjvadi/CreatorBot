package creatorv1

import "time"

// Support operations: what platform staff may ask about one customer bot from
// the monitoring group and the operator panel. Additive (PC-01).
//
//	producer: the monitor and panel roles · consumer: creator · v1
//	authorization: Caller HMAC. User set → creator answers only for that
//	               person's instance. Restart additionally needs an operator
//	               or the monitor.
//	timeout: check 15s, restart and find 5s
//
// No reply carries a token, a webhook address or Telegram's error text.
const (
	// SubjInstanceCheck — CheckRequest → CheckReply. At most one check per
	// instance per minute (failed_precondition, ReasonTooSoon). Nothing is
	// sent to the bot's users and no update is consumed.
	SubjInstanceCheck = "svc.v1.creator.instance.check"

	// SubjInstanceRestart — RestartRequest → Instance. The instance's own
	// container is stopped and started: data, token and version stay. At most
	// once a minute per instance.
	SubjInstanceRestart = "svc.v1.creator.instance.restart"

	// SubjInstanceFind — FindRequest → Instance, by the bot's @username.
	SubjInstanceFind = "svc.v1.creator.instance.find"

	// SubjInstanceNames — NamesRequest → NamesReply: the @username and owner
	// of many instances in one read, so a monitoring page can name its bots.
	// Operators and the monitor only. An id creator does not know is left out.
	SubjInstanceNames = "svc.v1.creator.instance.names"
)

// MaxNames bounds one NamesRequest.
const MaxNames = 500

// ReasonTooSoon — failed_precondition: the instance was checked or restarted
// less than a minute ago.
const ReasonTooSoon = "too_soon"

// Check steps, in the order they are reported.
const (
	StepContainer = "container"
	StepHealth    = "health"
	StepTelegram  = "telegram"
	StepUpdates   = "updates"
	StepDatabase  = "database"
	StepActivity  = "activity"
)

// Step results. Unknown is never good news.
const (
	ResultOK      = "ok"
	ResultBad     = "bad"
	ResultUnknown = "unknown"
)

// Step codes: fixed words a consumer translates; one it does not know is
// shown as the result alone.
const (
	CodeStepStopped     = "stopped"     // the owner or the platform stopped it
	CodeStepStarting    = "starting"    // not up yet
	CodeStepFailed      = "failed"      // the server reports it failed
	CodeStepNoReport    = "no_report"   // no recent report from the server
	CodeStepUnreachable = "unreachable" // the server or Telegram did not answer
	CodeStepBadToken    = "bad_token"   // Telegram refuses the token
	CodeStepPolling     = "polling"     // no webhook: nothing to read from Telegram
	CodeStepDelivery    = "delivery"    // Telegram cannot deliver to the webhook
	CodeStepBacklog     = "backlog"     // updates are piling up
	CodeStepNoSource    = "no_source"   // nothing reports this yet
	CodeStepNoToken     = "no_token"    // creator holds no token for it
)

// CheckRequest asks what is wrong with one instance.
type CheckRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	User     string `json:"user,omitempty"`
}

// CheckStep is one thing that was looked at.
type CheckStep struct {
	Step   string `json:"step"`
	Result string `json:"result"`
	Code   string `json:"code,omitempty"`
}

// CheckReply is the outcome of a check.
type CheckReply struct {
	Instance     string      `json:"instance"`
	At           time.Time   `json:"at"`
	Steps        []CheckStep `json:"steps"`
	LastActivity time.Time   `json:"last_activity,omitzero"`
}

// RestartRequest asks for one instance to be stopped and started.
type RestartRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	// Operator is the person who asked, for the record.
	Operator string `json:"operator"`
}

// FindRequest names a bot by its @username, with or without the "@".
type FindRequest struct {
	Caller   Caller `json:"caller"`
	Username string `json:"username"`
}

// NamesRequest asks who some instances are; at most MaxNames of them.
type NamesRequest struct {
	Caller    Caller   `json:"caller"`
	Instances []string `json:"instances"`
}

// InstanceName is how an operator knows one bot.
type InstanceName struct {
	Instance string `json:"instance"`
	// Username is the bot's @username without the "@"; empty when unknown.
	Username string `json:"username,omitempty"`
	// Owner is the owner's Telegram id, without the "user:" prefix.
	Owner string `json:"owner,omitempty"`
}

// NamesReply holds the instances creator knows.
type NamesReply struct {
	Items []InstanceName `json:"items"`
}
