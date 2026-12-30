// Package aiv1 is the contract of aigate, the platform's AI service: a rented
// bot asks for a chat completion, the owner of that bot pays for it from their
// wallet, and the operator sets what it costs.
//
// # Who is asking, and who pays
//
// The product NATS role is shared by every product container, so an instance id
// on the wire proves nothing. When the owner of a bot switches AI on (through
// the panel), aigate issues a random instance key; only its hash is stored. A
// chat or status request must carry that key. The payer is never read from a
// request: aigate asks creator who owns the authenticated instance.
//
// # One key, one call, one charge
//
// Every chat carries an idempotency key. aigate calls the model at most once
// for a key and charges at most once for it. The answer itself is never stored;
// a replica keeps it in memory for a short while so that a caller that lost the
// reply can ask again with the same key. After that, or on another replica, the
// same key answers ReasonAnswerUnavailable or ReasonOutcomeUnknown and nothing
// is charged again.
//
// # Money
//
// Amounts are integer nano-TON (1 TON = 1e9). Upstream prices are integer
// nano-USD. A price is rounded up.
package aiv1

import "time"

// Subjects, following svc.v1.<service>.<endpoint>.
const (
	// SubjChat — command. One completion.
	// producer: any product · consumer: aigate · timeout: ChatTimeout
	// retry: safe with the same Key · idempotency: (Instance, Key)
	// authorization: InstanceKey
	SubjChat = "svc.v1.ai.chat"

	// SubjStatus — query. Whether AI is on for this instance, the balance
	// state, the price per model and this month's use.
	// producer: any product · consumer: aigate · timeout: QueryTimeout
	// retry: safe · authorization: InstanceKey
	SubjStatus = "svc.v1.ai.status"

	// SubjOwnerStatus — query. The same, asked by the panel for a signed-in
	// owner (aigate checks with creator that the user owns the instance).
	// producer: panel · consumer: aigate · timeout: QueryTimeout · retry: safe
	SubjOwnerStatus = "svc.v1.ai.owner.status"

	// SubjOwnerSet — command. The owner's switch: on or off, their daily limit,
	// a new instance key.
	// producer: panel · consumer: aigate · timeout: QueryTimeout
	// retry: safe (a repeat that asks for a new key issues another one)
	SubjOwnerSet = "svc.v1.ai.owner.set"

	// Operator subjects. producer: panel · consumer: aigate
	// timeout: QueryTimeout · retry: safe (saves replace)
	SubjAdminModels       = "svc.v1.ai.admin.models"
	SubjAdminModelSave    = "svc.v1.ai.admin.model.save"
	SubjAdminSettings     = "svc.v1.ai.admin.settings"
	SubjAdminSettingsSave = "svc.v1.ai.admin.settings.save"
	SubjAdminUsage        = "svc.v1.ai.admin.usage"

	// SubjQueue is aigate's queue group.
	SubjQueue = "ai-workers"
)

// ProductSubjects are the subjects a rented product may publish to.
func ProductSubjects() []string { return []string{SubjChat, SubjStatus} }

// PanelSubjects are the subjects only the panel may publish to.
func PanelSubjects() []string {
	return []string{SubjOwnerStatus, SubjOwnerSet, SubjAdminModels, SubjAdminModelSave,
		SubjAdminSettings, SubjAdminSettingsSave, SubjAdminUsage}
}

// AllSubjects is everything aigate answers.
func AllSubjects() []string { return append(ProductSubjects(), PanelSubjects()...) }

// Timeouts a caller uses.
const (
	// ChatTimeout is how long a caller must wait for a chat reply. aigate
	// charges only for an answer it produced inside this window, so a caller
	// that gives up earlier pays for answers it never reads.
	ChatTimeout = 90 * time.Second
	// QueryTimeout covers every other subject.
	QueryTimeout = 5 * time.Second
)

// Bounds on a chat request.
const (
	MaxMessages     = 64
	MaxTools        = 32
	MaxRequestBytes = 256 * 1024
	MaxKeyLen       = 128
)

// Reasons, in errorsv1's DetailReason. Error messages never carry upstream
// text.
const (
	// ReasonAIOff — the owner has not switched AI on, or the operator switched
	// the service off.
	ReasonAIOff = "ai_off"
	// ReasonBadInstanceKey — unknown instance or wrong key.
	ReasonBadInstanceKey = "bad_instance_key"
	// ReasonInstanceNotRunning — creator says the bot is not running.
	ReasonInstanceNotRunning = "instance_not_running"
	// ReasonRateUnavailable — no current TON/USD rate.
	ReasonRateUnavailable = "rate_unavailable"
	// ReasonInsufficientBalance — the largest possible price cannot be held.
	ReasonInsufficientBalance = "insufficient_balance"
	// ReasonUnknownModel — no such alias, or it has no price, or it is off.
	ReasonUnknownModel = "unknown_model"
	// ReasonTooLarge — the request is over a bound.
	ReasonTooLarge = "too_large"
	// ReasonRateLimited — too many requests from this instance this minute.
	ReasonRateLimited = "rate_limited"
	// ReasonDailyLimit — the owner's own daily limit.
	ReasonDailyLimit = "daily_limit"
	// ReasonPlatformCeiling — the platform's daily ceiling.
	ReasonPlatformCeiling = "platform_ceiling"
	// ReasonUpstreamError — the model call failed. Nothing was charged. A retry
	// needs a new Key.
	ReasonUpstreamError = "upstream_error"
	// ReasonInProgress — this Key is being worked on. Ask again shortly.
	ReasonInProgress = "in_progress"
	// ReasonOutcomeUnknown — an earlier attempt with this Key was interrupted.
	// Nothing was charged. A retry needs a new Key.
	ReasonOutcomeUnknown = "outcome_unknown"
	// ReasonAnswerUnavailable — this Key was answered and charged once; the
	// answer is no longer held.
	ReasonAnswerUnavailable = "answer_unavailable"
	// ReasonKeyReused — the Key was used for a different request.
	ReasonKeyReused = "key_reused"
	// ReasonWalletUnavailable and ReasonCreatorUnavailable — a platform service
	// did not answer. Nothing was sent upstream.
	ReasonWalletUnavailable  = "wallet_unavailable"
	ReasonCreatorUnavailable = "creator_unavailable"
)
