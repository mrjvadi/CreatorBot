package creatorv1

import (
	"fmt"
	"strings"
)

// Release kinds and the automatic installation of bug fixes
// (agentmanager/UPGRADE-CHOICE.md R10-R16).
//
// Metadata (PC-05) for both subjects: command · request/reply · version v1 ·
// producer: the panel role only (operator) · consumer: creator ·
// authorization: Caller HMAC, operator; By is recorded in the version audit
// log · timeout 5s · retry: safe with the same Key · correlation: the Key.
const (
	// SubjAdminVersionKind sets or corrects what a release is, until it is
	// released. SetVersionKind → VersionChanged.
	SubjAdminVersionKind = "svc.v1.creator.admin.version.kind"

	// SubjAdminProductAutoFixes turns the automatic installation of fixes on
	// or off for a product. SetAutoFixes → AutoFixesChanged.
	SubjAdminProductAutoFixes = "svc.v1.creator.admin.product.autofixes"
)

// VersionKind says who decides that a bot moves to a release.
type VersionKind string

const (
	// KindFeature — the bot's owner chooses it.
	KindFeature VersionKind = "feature"
	// KindFix — creator installs it on every older bot of its X.Y line.
	KindFix VersionKind = "fix"
	// KindSecurity — forced; releasing it raises the security floor.
	KindSecurity VersionKind = "security"
)

// RolloutFix — the automatic rollout creator makes for a released fix.
const RolloutFix RolloutKind = "fix"

// ItemReasonAutoFixesOff — pending: the operator turned automatic fixes off.
const ItemReasonAutoFixesOff = "auto_fixes_off"

// Refusals of SubjAdminVersionKind (errors/v1 Details["reason"]).
const (
	// ReasonKindLocked — the release was already released.
	ReasonKindLocked = "kind_locked"
	// ReasonFixNeedsSemver — a fix is labelled X.Y.Z, nothing more.
	ReasonFixNeedsSemver = "fix_needs_semver"
)

// VersionLine is how the running bots of a product spread over its X.Y lines.
type VersionLine struct {
	// Line is "X.Y", or "" for releases whose label is not X.Y.Z.
	Line    string `json:"line"`
	Running int    `json:"running"`
	// NewestFix is the newest released fix of the line, "" when it has none.
	NewestFix string `json:"newest_fix,omitempty"`
}

// SetVersionKind sets a release's kind. An empty Kind means feature.
type SetVersionKind struct {
	Caller    Caller      `json:"caller"`
	Key       string      `json:"key"`
	VersionID string      `json:"version_id"`
	Kind      VersionKind `json:"kind,omitempty"`
	By        string      `json:"by"`
}

// Validate checks the shape of the request.
func (r SetVersionKind) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	switch r.Kind {
	case "", KindFeature, KindFix, KindSecurity:
	default:
		return fmt.Errorf("creatorv1: kind is feature, fix or security")
	}
	if r.VersionID == "" {
		return fmt.Errorf("creatorv1: version_id is required")
	}
	return nil
}

// SetAutoFixes switches a product's automatic fixes.
type SetAutoFixes struct {
	Caller  Caller `json:"caller"`
	Key     string `json:"key"`
	Product string `json:"product"` // slug
	Enabled bool   `json:"enabled"`
	By      string `json:"by"`
}

// Validate checks the shape of the request.
func (r SetAutoFixes) Validate() error {
	if err := validateAdminCommand(r.Caller, r.Key, r.By); err != nil {
		return err
	}
	if strings.TrimSpace(r.Product) == "" {
		return fmt.Errorf("creatorv1: product is required")
	}
	return nil
}

// AutoFixesChanged answers SubjAdminProductAutoFixes.
type AutoFixesChanged struct {
	Product string `json:"product"`
	Enabled bool   `json:"enabled"`
}
