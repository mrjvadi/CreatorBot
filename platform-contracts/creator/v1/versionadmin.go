package creatorv1

import (
	"fmt"
	"regexp"
	"strings"
)

// The operator decides which releases customers see (UPGRADE-CHOICE.md R1,
// and the three states below). Four commands, all panel-only, all carrying
// Caller, an idempotency Key and By (the operator, recorded in the audit log
// next to the Key: a repeat of a Key answers what the first one did).
//
// Metadata (PC-05):
//
//	kind: command · request/reply · version: v1
//	producer: the panel role, and no other (platform-nats roles; no Telegram
//	          bot and no product holds these, TestNoBotRoleHoldsAnyAdminSubject)
//	consumer: creator
//	authorization: Caller HMAC, operator
//	timeout: 5s; each command is one database transaction
//	retry: safe with the same Key
const (
	// SubjAdminVersionState — move a release between dev, released and
	// withdrawn. SetVersionState → VersionChanged.
	SubjAdminVersionState = "svc.v1.creator.admin.version.state"

	// SubjAdminVersionLabel — rename a release ("0.1.0"). The label is only a
	// name: the order of releases is the order they were created in.
	// SetVersionLabel → VersionChanged.
	SubjAdminVersionLabel = "svc.v1.creator.admin.version.label"

	// SubjAdminVersionDelete — delete a release that was never used, for
	// real; one that was used is withdrawn instead (VersionChanged.Outcome
	// says which). DeleteVersion → VersionChanged.
	SubjAdminVersionDelete = "svc.v1.creator.admin.version.delete"

	// SubjAdminPlanVersion — make a plan sell another released release of
	// its product. Running bots are not touched. MovePlanVersion →
	// VersionChanged.
	SubjAdminPlanVersion = "svc.v1.creator.admin.plan.version"
)

// VersionState is what customers can do with a release.
type VersionState string

const (
	// VersionDev — not released and not withdrawn: hidden from customers;
	// a platform admin may install it on their own bots to test it.
	VersionDev VersionState = "dev"
	// VersionReleased — customers see it and may choose it.
	VersionReleased VersionState = "released"
	// VersionWithdrawn — broken: nobody can choose it, no purchase installs
	// it, bots already on it keep running and their owners are told once.
	VersionWithdrawn VersionState = "withdrawn"
)

// Valid reports whether s is one of the three states.
func (s VersionState) Valid() bool {
	return s == VersionDev || s == VersionReleased || s == VersionWithdrawn
}

// Reasons of refusals of the four commands (errors/v1 Details["reason"]).
const (
	// ReasonPlansUseVersion — a plan that is not archived still sells the
	// release: move it first (SubjAdminPlanVersion). Message names the plans.
	ReasonPlansUseVersion = "plans_use_version"
	// ReasonIsSecurityFloor — the release is the product's security floor.
	ReasonIsSecurityFloor = "is_security_floor"
	// ReasonBadTransition — not a move the three states allow (a withdrawn
	// release goes back to dev before it is released again).
	ReasonBadTransition = "bad_transition"
	// ReasonLabelTaken — another release of the product already has the label.
	ReasonLabelTaken = "label_taken"
	// ReasonBadLabel — the label is not "1.2.3" or "1.2.3-rc.1".
	ReasonBadLabel = "bad_label"
	// ReasonVersionInUse — the release was used, so it cannot be deleted.
	ReasonVersionInUse = "version_in_use"
	// ReasonReasonRequired — a withdrawal needs a reason (at most 200 characters).
	ReasonReasonRequired = "reason_required"
	// ReasonNotReleased — the target of a plan move is not a released release
	// of the plan's product (or is below the security floor, or is not prepared).
	ReasonNotReleased = "target_not_released"
)

// MaxWithdrawReason is the longest reason a withdrawal may carry.
const MaxWithdrawReason = 200

var labelRe = regexp.MustCompile(`^\d+\.\d+\.\d+([-.][0-9A-Za-z.]+)?$`)

// ValidLabel reports whether label is a release name creator accepts.
func ValidLabel(label string) bool { return len(label) <= 64 && labelRe.MatchString(label) }

// VersionPlan is a plan that sells a release.
type VersionPlan struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Archived bool   `json:"archived"`
}

// VersionChanged answers the four commands.
type VersionChanged struct {
	ID    string       `json:"id"`
	State VersionState `json:"state,omitempty"`
	// Outcome is "" for state/label/plan moves, and for a delete "deleted"
	// (the release is gone) or "withdrawn" (it was used, so it was withdrawn).
	Outcome string `json:"outcome,omitempty"`
}

// Outcomes of SubjAdminVersionDelete.
const (
	OutcomeDeleted   = "deleted"
	OutcomeWithdrawn = "withdrawn"
)

// SetVersionState moves a release to a state. Reason is required, and only
// read, when State is withdrawn.
type SetVersionState struct {
	Caller    Caller       `json:"caller"`
	Key       string       `json:"key"`
	VersionID string       `json:"version_id"`
	State     VersionState `json:"state"`
	Reason    string       `json:"reason,omitempty"`
	By        string       `json:"by"`
}

// Validate checks the shape of the request.
func (r SetVersionState) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	switch {
	case r.VersionID == "" || !r.State.Valid():
		return fmt.Errorf("creatorv1: version_id and a valid state are required")
	case r.State == VersionWithdrawn && strings.TrimSpace(r.Reason) == "":
		return fmt.Errorf("creatorv1: a withdrawal needs a reason")
	case len([]rune(strings.TrimSpace(r.Reason))) > MaxWithdrawReason:
		return fmt.Errorf("creatorv1: the reason is at most %d characters", MaxWithdrawReason)
	}
	return nil
}

// SetVersionLabel renames a release.
type SetVersionLabel struct {
	Caller    Caller `json:"caller"`
	Key       string `json:"key"`
	VersionID string `json:"version_id"`
	Label     string `json:"label"`
	By        string `json:"by"`
}

// Validate checks the shape of the request.
func (r SetVersionLabel) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	if r.VersionID == "" || !ValidLabel(r.Label) {
		return fmt.Errorf("creatorv1: version_id and a label like 1.2.3 are required")
	}
	return nil
}

// DeleteVersion deletes a release, or withdraws it when it was used.
type DeleteVersion struct {
	Caller    Caller `json:"caller"`
	Key       string `json:"key"`
	VersionID string `json:"version_id"`
	// Reason is used when the release has to be withdrawn instead.
	Reason string `json:"reason,omitempty"`
	By     string `json:"by"`
}

// Validate checks the shape of the request.
func (r DeleteVersion) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	if r.VersionID == "" || len([]rune(strings.TrimSpace(r.Reason))) > MaxWithdrawReason {
		return fmt.Errorf("creatorv1: version_id is required and the reason at most %d characters", MaxWithdrawReason)
	}
	return nil
}

// MovePlanVersion makes a plan sell another release.
type MovePlanVersion struct {
	Caller    Caller `json:"caller"`
	Key       string `json:"key"`
	PlanID    string `json:"plan_id"`
	VersionID string `json:"version_id"`
	By        string `json:"by"`
}

// Validate checks the shape of the request.
func (r MovePlanVersion) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	if r.PlanID == "" || r.VersionID == "" {
		return fmt.Errorf("creatorv1: plan_id and version_id are required")
	}
	return nil
}

func validateAdminCommand(c Caller, key, by string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	switch {
	case key == "" || len(key) > 200:
		return fmt.Errorf("creatorv1: key is required (at most 200 bytes)")
	case by == "":
		return fmt.Errorf("creatorv1: by is required")
	}
	return nil
}
