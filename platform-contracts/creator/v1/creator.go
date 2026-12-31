// Package creatorv1 is creator's API on the bus: what a customer console
// asks in order to sell, renew, list and top up, and what a platform operator
// asks to run the shop.
//
// Every request carries a Caller (service id and key), as wallet/v1 does:
// NATS has no per-subject authorization here (G-31), so the key is what
// stands between a NATS client and the ability to create purchases in other
// people's names. The console authenticates the person; creator trusts the
// console's word about who the person is, and only the console's.
//
// Version upgrades and rollouts (rollout.go) are additive to this file.
//
// Money never appears here as a bare number: every price and amount is a
// money/v1 wire amount, asset and minor units together.
package creatorv1

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Service is the subject prefix.
const Service = "svc.v1.creator"

// Subjects.
const (
	// Customer-facing.
	SubjUserStart = "svc.v1.creator.user.start" // ForUser → UserStarted
	SubjCatalog   = "svc.v1.creator.catalog"    // CatalogRequest → Catalog
	SubjPurchase  = "svc.v1.creator.purchase"   // PurchaseRequest → Purchase
	SubjPurchases = "svc.v1.creator.purchases"  // ForUser → PurchaseList
	SubjInstances = "svc.v1.creator.instances"  // ForUser → InstanceList
	SubjInstance  = "svc.v1.creator.instance"   // InstanceRequest → Instance
	SubjRenew     = "svc.v1.creator.renew"      // RenewRequest → Purchase

	// Automatic renewal on or off for an instance's subscription. Cancelling
	// keeps the bot running to the end of the term it was paid for; resuming
	// before the end undoes it.
	SubjRenewalCancel = "svc.v1.creator.renewal.cancel" // RenewalRequest → Instance
	SubjRenewalResume = "svc.v1.creator.renewal.resume" // RenewalRequest → Instance
	SubjTopup         = "svc.v1.creator.topup"          // TopupRequest → Topup
	SubjTopups        = "svc.v1.creator.topups"         // ForUser → TopupList

	// Custom domains for an instance's public surface (edge DESIGN §۵).
	SubjDomainAdd    = "svc.v1.creator.domain.add"    // DomainRequest → Domain
	SubjDomainVerify = "svc.v1.creator.domain.verify" // DomainRequest → Domain
	SubjDomainRemove = "svc.v1.creator.domain.remove" // DomainRequest → Domain
	SubjDomainMain   = "svc.v1.creator.domain.main"   // DomainRequest → Domain
	SubjDomains      = "svc.v1.creator.domains"       // InstanceRequest → DomainList

	// Edge-facing. Only the edge role may ask (platform-nats roles): "may I
	// get a certificate for this host" and "where does this host go".
	SubjEdgeAllow = "svc.v1.creator.edge.allow" // EdgeHostRequest → EdgeAllow
	SubjEdgeRoute = "svc.v1.creator.edge.route" // EdgeHostRequest → EdgeRoute

	// Operator-facing. The caller is a service; whether the person behind it
	// is an operator is the console's decision, made before the call.
	SubjAdminStats           = "svc.v1.creator.admin.stats"            // AdminRequest → Stats
	SubjAdminInstances       = "svc.v1.creator.admin.instances"        // Page → InstanceList
	SubjAdminPurchases       = "svc.v1.creator.admin.purchases"        // Page → PurchaseList
	SubjAdminServerPlacement = "svc.v1.creator.admin.server.placement" // SetServerPlacement → ServerPlacement
	SubjAdminServers         = "svc.v1.creator.admin.servers"          // AdminRequest → ServerList
	SubjAdminTopups          = "svc.v1.creator.admin.topups"           // TopupsRequest → TopupList
	SubjAdminTopupDecide     = "svc.v1.creator.admin.topup.decide"     // DecideTopup → Topup
	SubjAdminSlots           = "svc.v1.creator.admin.instance.slots"   // SetSlots → Instance
	SubjAdminDeposits        = "svc.v1.creator.admin.deposits"         // DepositsRequest → DepositList
	SubjAdminReconciliations = "svc.v1.creator.admin.reconciliations"  // ReconciliationsRequest → ReconciliationList

	// SubjQueue is creator's queue group.
	SubjQueue = "creator-workers"
)

// ReasonBotAlreadyActive is the reason (errors/v1 Details["reason"], under
// failed_precondition) of a purchase refused because the Telegram bot it names
// already has a live instance, or a purchase on its way to one. Nothing was
// held. Every front end maps it to its own text.
const ReasonBotAlreadyActive = "bot_already_active"

// Reasons for refusing before any money moves (PACKAGES.md S3, S4). The caller
// shows its own wording: "no_capacity_free" is the free pool being full,
// "no_capacity" is the paid pool.
const (
	ReasonNoCapacityFree = "no_capacity_free"
	ReasonNoCapacity     = "no_capacity"
	ReasonLimitPerUser   = "limit_per_user"
)

// Caller identifies the calling service.
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// Validate checks the caller identified itself.
func (c Caller) Validate() error {
	switch {
	case c.ServiceID == "" || strings.ContainsAny(c.ServiceID, " \t\n"):
		return fmt.Errorf("creatorv1: service_id is required")
	case c.ServiceKey == "":
		return fmt.Errorf("creatorv1: service_key is required")
	}
	return nil
}

// Money is an amount on the wire: asset and minor units, never one without
// the other.
type Money struct {
	Asset string `json:"asset"`
	Minor int64  `json:"minor"`
}

// ── catalogue ──────────────────────────────────────────────────────────────

// CatalogRequest asks what is for sale.
type CatalogRequest struct {
	Caller Caller `json:"caller"`
}

// Catalog is the shop window.
type Catalog struct {
	Products []Product `json:"products"`
}

// Product is one kind of bot, with its plans.
type Product struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Plans       []Plan `json:"plans"`
}

// Plan is one way to rent a product.
type Plan struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Free      bool   `json:"free"`
	Price     Money  `json:"price"` // zero when free
	TermDays  int    `json:"term_days"`
	Renewable bool   `json:"renewable"`
	GraceDays int    `json:"grace_days"`
	// TrafficBytes is added to the customer's one account traffic balance
	// when this plan is bought or renewed (LAW-TRAFFIC-01). It is not a
	// per-bot allowance.
	TrafficBytes int64  `json:"traffic_bytes"`
	Version      string `json:"version"` // the release this plan sells today

	// PlatformSlots is how many platform-owned membership buttons an
	// instance on this plan starts with: one on a free plan, none on a
	// paid one. Shown before buying, so nobody is surprised.
	PlatformSlots int `json:"platform_slots"`

	// MaxDomains is how many of their own domains an instance on this plan
	// may add (edge DESIGN §۵). Shown before buying: it is part of what the
	// plan sells. The platform's default address is not counted.
	MaxDomains int `json:"max_domains"`

	// Full is true when no server that fits this plan has room right now;
	// FullFree says whether the missing room is the free pool's (the wording
	// differs, S4). The plan stays listed so the shop can say "currently full".
	Full bool `json:"full,omitempty"`
}

// ── purchases ──────────────────────────────────────────────────────────────

// PurchaseRequest buys one term of a plan for a person.
type PurchaseRequest struct {
	Caller Caller `json:"caller"`

	// User is the buyer, in the platform's "kind:id" spelling ("user:123").
	User string `json:"user"`
	Plan string `json:"plan"`

	// Title is what the buyer calls the bot; Username its Telegram @name,
	// resolved by the console from the token before asking. Settings is the
	// product's own configuration (bot_token among them), which creator
	// stores sealed and hands to the provisioner unread.
	Title    string          `json:"title"`
	Username string          `json:"username"`
	Settings json.RawMessage `json:"settings"`

	// Key makes the request idempotent: the same key from the same user
	// returns the purchase it created the first time. The console derives
	// it from something stable (a form submission id), never a random.
	Key string `json:"key"`
}

// Validate checks the request is answerable.
func (r PurchaseRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Plan == "":
		return fmt.Errorf("creatorv1: plan is required")
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	case len(r.Title) > 80:
		return fmt.Errorf("creatorv1: title is too long")
	case len(r.Settings) > 16<<10:
		return fmt.Errorf("creatorv1: settings are too large")
	case len(r.Settings) > 0 && !json.Valid(r.Settings):
		return fmt.Errorf("creatorv1: settings are not valid JSON")
	}
	return nil
}

// Purchase is one purchase as the console shows it.
type Purchase struct {
	ID           string    `json:"id"`
	Kind         string    `json:"kind"` // new, renewal
	User         string    `json:"user"`
	Plan         string    `json:"plan"`
	PlanTitle    string    `json:"plan_title"`
	Product      string    `json:"product"` // slug
	ProductTitle string    `json:"product_title"`
	Free         bool      `json:"free"`
	Price        Money     `json:"price"`
	State        string    `json:"state"` // requested, held, provisioning, completed, refused, failed
	Failure      string    `json:"failure,omitempty"`
	Instance     string    `json:"instance,omitempty"`
	Title        string    `json:"title"`
	Username     string    `json:"username"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// PurchaseList is a page of purchases.
type PurchaseList struct {
	Items []Purchase `json:"items"`
	Total int        `json:"total"`
}

// ForUser scopes a listing to one person.
type ForUser struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
}

// Validate checks the scope.
func (r ForUser) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if !strings.HasPrefix(r.User, "user:") {
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	}
	return nil
}

// ── instances ──────────────────────────────────────────────────────────────

// Instance is a rented bot as the console shows it.
type Instance struct {
	ID string `json:"id"`
	// PublicID is the uuid a customer sees instead of ID (which is the
	// platform's own). Additive: empty from a creator that predates it.
	PublicID     string `json:"public_id,omitempty"`
	User         string `json:"user"`
	Product      string `json:"product"` // slug
	ProductTitle string `json:"product_title"`
	Plan         string `json:"plan"`
	PlanTitle    string `json:"plan_title"`
	Free         bool   `json:"free"`
	Version      string `json:"version"`      // what it runs; changes only when an upgrade succeeded
	PlanVersion  string `json:"plan_version"` // what the plan sells today; differs while an upgrade is pending or after a rollback

	// PrevVersion is the release it ran before the last successful upgrade
	// (the one a manual rollback returns to); empty if it was never upgraded.
	PrevVersion string `json:"prev_version,omitempty"`

	// Upgrade is the instance's latest upgrade attempt, while it is running
	// or after it ended badly; nil when none is pending or interesting
	// (rollout.go).
	Upgrade  *InstanceUpgrade `json:"upgrade,omitempty"`
	Title    string           `json:"title"`
	Username string           `json:"username"`

	// Desired and Observed are creator's intent and agentmanager's last
	// word; Health folds them with report age into one of: healthy,
	// unhealthy, unknown, stopped.
	Desired  string `json:"desired"`
	Observed string `json:"observed"`
	Health   string `json:"health"`
	Failure  string `json:"failure,omitempty"`

	ExpiresAt  time.Time `json:"expires_at"`
	GraceUntil time.Time `json:"grace_until"`
	Cancelled  bool      `json:"cancelled"`
	Renewable  bool      `json:"renewable"`
	Renewals   int       `json:"renewals"`
	Price      Money     `json:"price"` // of a renewal

	PlatformSlots int `json:"platform_slots"`

	// AdminURL is where the instance's panel listens, for the console to
	// proxy to. Internal network only; the console never shows it.
	AdminURL string `json:"admin_url,omitempty"`

	// PublicURL is the instance's canonical public base — its active custom
	// domain, else its default subdomain — or "" for a product with no public
	// surface. Unlike AdminURL this one is meant to be shown.
	PublicURL string `json:"public_url,omitempty"`

	Server    string    `json:"server,omitempty"`
	CreatedAt time.Time `json:"created_at"`

	// Package is the package this bot lives in ("" for a single-bot plan).
	// Its term, renewal and cancellation are the package's.
	Package string `json:"package,omitempty"`
}

// InstanceList is a page of instances.
type InstanceList struct {
	Items []Instance `json:"items"`
	Total int        `json:"total"`
}

// InstanceRequest asks for one instance. With User set, the answer is only
// given if that person owns it — the console asks that way; an operator
// leaves User empty.
type InstanceRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	User     string `json:"user,omitempty"`

	// PlatformAdmin is read only by SubjInstanceVersions (see
	// SetInstanceVersion.PlatformAdmin).
	PlatformAdmin bool `json:"platform_admin,omitempty"`
}

// RenewRequest buys one more term for an instance's subscription.
type RenewRequest struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`
	Key      string `json:"key"`
}

// Validate checks the request.
func (r RenewRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Instance == "":
		return fmt.Errorf("creatorv1: instance is required")
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	}
	return nil
}

// ── top-ups ────────────────────────────────────────────────────────────────

// TopupRequest asks for money to be added to a wallet. Creator records the
// request; an operator approves it and only then is the wallet credited.
type TopupRequest struct {
	Caller    Caller `json:"caller"`
	User      string `json:"user"`
	Amount    Money  `json:"amount"`
	Method    string `json:"method"`    // "card", "crypto", "manual", ...
	Reference string `json:"reference"` // the payer's receipt/tx id, free text
}

// Validate checks the request.
func (r TopupRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Amount.Asset == "" || r.Amount.Minor <= 0:
		return fmt.Errorf("creatorv1: amount must be a positive amount of a named asset")
	case r.Method == "":
		return fmt.Errorf("creatorv1: method is required")
	case len(r.Reference) > 200:
		return fmt.Errorf("creatorv1: reference is too long")
	}
	return nil
}

// Topup is one request as shown.
type Topup struct {
	ID        int64  `json:"id"`
	User      string `json:"user"`
	Amount    Money  `json:"amount"`
	Method    string `json:"method"`
	Reference string `json:"reference"`
	// Memo is the comment the payer puts on the TON transfer:
	// "TP-<uuid v4>", lower case. Creator generates it; the id stays internal.
	Memo      string    `json:"memo"`
	State     string    `json:"state"` // pending, approved, rejected
	Note      string    `json:"note"`
	DecidedBy string    `json:"decided_by,omitempty"`
	DecidedAt time.Time `json:"decided_at"`
	CreatedAt time.Time `json:"created_at"`
}

// TopupList is a list of top-ups.
type TopupList struct {
	Items []Topup `json:"items"`

	// Total is how many top-ups match the operator's filter (admin.topups);
	// 0 on the customer's own list, which is not paged.
	Total int `json:"total,omitempty"`
}

// ── TON deposits (operator) ────────────────────────────────────────────────

// Deposit outcomes (ton_deposits.outcome). Only "credited" moved money;
// "pending_credit" is a credit in flight.
const (
	DepositPendingCredit = "pending_credit"
	DepositCredited      = "credited"
	DepositUnderpaid     = "underpaid"
	DepositNoMemo        = "no_memo"
	DepositUnknownMemo   = "unknown_memo"
	DepositAlreadyDone   = "already_decided"
	DepositBounced       = "bounced"
	DepositAborted       = "aborted"
	DepositWrongAsset    = "wrong_asset"
	DepositPredates      = "predates_request"
	DepositNotFinal      = "not_final"
	DepositRefused       = "wallet_refused"

	// DepositNotCredited is a filter value, not an outcome: every deposit
	// except credited ones.
	DepositNotCredited = "not_credited"

	// DepositOverpaid is a filter value too: credited deposits larger than
	// the request, whose excess was not credited.
	DepositOverpaid = "overpaid"
)

// DepositsRequest asks for the incoming TON transactions the deposit watcher
// has looked at. Operator only.
type DepositsRequest struct {
	Caller Caller `json:"caller"`
	// Outcome narrows to one outcome, or DepositNotCredited for all but
	// credited ones. Empty means every deposit.
	Outcome string `json:"outcome,omitempty"`
	// Query matches the transaction hash (prefix or any part), the comment
	// (memo) or the source address.
	Query  string `json:"query,omitempty"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

// Deposit is one incoming transaction as the operator sees it.
type Deposit struct {
	Hash    string    `json:"hash"` // 64 hex digits
	LT      int64     `json:"lt"`
	Time    time.Time `json:"time"` // when the chain generated it
	Source  string    `json:"source"`
	Amount  Money     `json:"amount"` // TON, nanoton
	Comment string    `json:"comment"`
	// Requested is what the matched top-up asked for; nil when none matched.
	Requested *Money `json:"requested,omitempty"`
	// TopupID and Memo name the top-up the comment matched; 0 and "" when none did.
	TopupID    int64     `json:"topup_id,omitempty"`
	Memo       string    `json:"memo,omitempty"`
	Outcome    string    `json:"outcome"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
	ResolvedAt time.Time `json:"resolved_at"` // zero while pending_credit
}

// Reconcile is the last comparison of the deposit address's on-chain balance
// with the wallet's ledger (wallet/TONWATCH.md section 13). All amounts are
// nanoton.
type Reconcile struct {
	At      time.Time `json:"at"`
	OnChain int64     `json:"on_chain"`
	// Credited is what the ledger has taken from chain:ton, less anything
	// sent back to it.
	Credited int64 `json:"credited"`
	// Unmatched is the sum of deposits that were not credited, plus the
	// excess of overpaid ones.
	Unmatched int64 `json:"unmatched"`
	// Difference is OnChain - Credited - Unmatched.
	Difference int64 `json:"difference"`
	// Shortfall is Credited - OnChain when positive: the dangerous direction.
	Shortfall int64 `json:"shortfall"`
	// Tolerance is the fee allowance the verdict used.
	Tolerance int64 `json:"tolerance"`
	// Status: ok, surplus, lagging, shortfall or error.
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Reconcile statuses.
const (
	ReconcileOK        = "ok"
	ReconcileSurplus   = "surplus"   // chain holds more than the ledger explains
	ReconcileLagging   = "lagging"   // the watcher has not read the chain's latest transaction yet
	ReconcileShortfall = "shortfall" // the ledger owes more than the chain holds
	ReconcileError     = "error"     // the comparison could not be made
)

// DepositList is a page of deposits and the latest reconciliation.
type DepositList struct {
	Items []Deposit `json:"items"`
	Total int       `json:"total"`
	// Reconcile is nil until the reconciler has run once (or when it is off).
	Reconcile *Reconcile `json:"reconcile,omitempty"`
	// Watching is false when the deposit watcher is not configured.
	Watching bool `json:"watching"`
}

// ── operator ───────────────────────────────────────────────────────────────

// AdminRequest is a bare authenticated request.
type AdminRequest struct {
	Caller Caller `json:"caller"`
}

// Page asks for a page of a listing.
type Page struct {
	Server string `json:"server,omitempty"` // exact server ID for the operator instance list
	Caller Caller `json:"caller"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`

	// Query narrows the list by a free-text match on what the operator can
	// read in the row (bot title or username, owner id, instance or purchase
	// id). Empty means everything.
	Query string `json:"query,omitempty"`

	// Status narrows the list to one state: for instances a Health value
	// (healthy, unhealthy, unknown, stopped), for purchases a purchase state.
	// Empty means every state.
	Status string `json:"status,omitempty"`
}

// Stats is the operator's dashboard.
type Stats struct {
	Instances       int `json:"instances"`
	Running         int `json:"running"`
	Unhealthy       int `json:"unhealthy"`
	Users           int `json:"users"`
	PurchasesToday  int `json:"purchases_today"`
	Purchases7d     int `json:"purchases_7d"`
	PendingTopups   int `json:"pending_topups"`
	Servers         int `json:"servers"`
	ServersDraining int `json:"servers_draining"`
	Capacity        int `json:"capacity"`
	Used            int `json:"used"`
}

// Server is one machine as the operator sees it.
type Server struct {
	Role            string    `json:"role"`
	AgentCapacity   int       `json:"agent_capacity"`
	PlacementPaused bool      `json:"placement_paused"`
	ID              string    `json:"id"`
	Region          string    `json:"region"`
	Capacity        int       `json:"capacity"`
	Used            int       `json:"used"`
	MemoryFreeMB    int64     `json:"memory_free_mb"`
	Draining        bool      `json:"draining"`
	LastSeen        time.Time `json:"last_seen"`

	// CapacityOverride is the operator's number when set (Capacity equals it).
	CapacityOverride *int `json:"capacity_override,omitempty"`

	// Host facts, valid only when HostKnown (an agent that does not report
	// them reads as unknown; never as zero).
	HostKnown      bool    `json:"host_known"`
	MemTotalMB     int64   `json:"mem_total_mb,omitempty"`
	MemAvailableMB int64   `json:"mem_available_mb,omitempty"`
	CPUCount       int     `json:"cpu_count,omitempty"`
	Load1          float64 `json:"load1,omitempty"`
	Load5          float64 `json:"load5,omitempty"`

	// The advice: SuggestedKnown false means no suggestion (unknown host).
	SuggestedKnown    bool   `json:"suggested_known"`
	SuggestedCapacity int    `json:"suggested_capacity,omitempty"`
	SuggestedReason   string `json:"suggested_reason,omitempty"`

	// Tags are the operator's labels (S1); AcceptUntagged is the switch that
	// lets plans without tags install here. Slots lists, per tag the server
	// carries, free/total across the whole fleet.
	Tags           []string `json:"tags"`
	AcceptUntagged bool     `json:"accept_untagged"`
}

// TagSlot is the free and total room under one server tag (S5).
type TagSlot struct {
	Tag   string `json:"tag"`
	Free  int    `json:"free"`
	Total int    `json:"total"`
	// Servers is how many servers carry the tag.
	Servers int `json:"servers"`
}

type SetServerPlacement struct {
	Caller   Caller  `json:"caller"`
	Server   string  `json:"server"`
	Operator string  `json:"operator"`
	Paused   *bool   `json:"paused,omitempty"`
	Capacity *int    `json:"capacity,omitempty"`
	Role     *string `json:"role,omitempty"`
	Reason   string  `json:"reason"`

	// Tags replaces the server's tags when non-nil (an empty list clears
	// them); AcceptUntagged is the S1 switch.
	Tags           *[]string `json:"tags,omitempty"`
	AcceptUntagged *bool     `json:"accept_untagged,omitempty"`
}

type ServerPlacement struct {
	Saved bool `json:"saved"`
}

// ServerList lists servers.
type ServerList struct {
	Items []Server `json:"items"`

	// TagSlots is the per-tag free/total (S5), tags sorted.
	TagSlots []TagSlot `json:"tag_slots,omitempty"`
}

// TopupsRequest lists top-ups for the operator.
type TopupsRequest struct {
	Caller      Caller `json:"caller"`
	PendingOnly bool   `json:"pending_only"`

	// Paging and a free-text match on user id or reference, like Page.
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Query  string `json:"query,omitempty"`
}

// DecideTopup approves or rejects one. By is the operator, for the record.
type DecideTopup struct {
	Caller  Caller `json:"caller"`
	ID      int64  `json:"id"`
	Approve bool   `json:"approve"`
	By      string `json:"by"`
	Note    string `json:"note"`
}

// SetSlots changes how many platform buttons an instance carries.
type SetSlots struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	Slots    int    `json:"slots"`
}

// ── domains ────────────────────────────────────────────────────────────────

// Domain kinds and states (edge DESIGN §۵).
const (
	DomainDefault = "default" // the platform's <slug>.<BOTS_DOMAIN>, always there
	DomainCustom  = "custom"  // the customer's own

	DomainPending  = "pending"  // added; the TXT record is not seen yet
	DomainVerified = "verified" // TXT seen; DNS does not point at the edge yet
	DomainActive   = "active"   // TXT and CNAME/A both right: served, certificates allowed
	DomainDangling = "dangling" // was active, DNS no longer points here: no new certificates
	DomainRemoved  = "removed"  // gone; kept only so the history shows it
)

// DomainRequest adds, re-checks or removes one host on an instance. User is
// required for the customer subjects: only the instance's owner may touch its
// domains.
type DomainRequest struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`
	Host     string `json:"host"`
}

// Validate checks the request's shape. Whether the host is acceptable (not a
// wildcard, not under a platform zone, not taken) is creator's decision.
func (r DomainRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must look like user:<telegram id>")
	case r.Instance == "":
		return fmt.Errorf("creatorv1: instance is required")
	case r.Host == "" || len(r.Host) > 253 || strings.ContainsAny(r.Host, " \t\n/:*@"):
		return fmt.Errorf("creatorv1: host must be a plain DNS name")
	}
	return nil
}

// Domain is one host an instance answers on, with what the customer must put
// in DNS. The TXT value is not a secret: it ends up in public DNS, and what
// proves ownership is the ability to publish it there.
type Domain struct {
	Host     string `json:"host"`
	Instance string `json:"instance"`
	Kind     string `json:"kind"`
	State    string `json:"state"`

	// Canonical marks the one host the instance's PublicURL is built from
	// right now.
	Canonical bool `json:"canonical"`

	// Preferred marks the host the owner chose as the main address
	// (domain.main). A new domain never becomes the main address by itself:
	// the links the bot hands out change only when the owner says so. The
	// preferred host is canonical while it is active; when it stops being
	// active the default address is, and it becomes canonical again by
	// itself once it recovers.
	Preferred bool `json:"preferred,omitempty"`

	// What to put in DNS (custom domains only).
	TXTName  string `json:"txt_name,omitempty"`  // _platform-verify.<host>
	TXTValue string `json:"txt_value,omitempty"` // pv1-<random>
	Target   string `json:"target,omitempty"`    // the CNAME target: edge.<BOTS_DOMAIN>

	// Failure says, in plain words, what the last check found wrong.
	Failure string `json:"failure,omitempty"`

	CheckedAt  time.Time `json:"checked_at,omitempty"`
	VerifiedAt time.Time `json:"verified_at,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// DomainList is every host of one instance.
type DomainList struct {
	Items []Domain `json:"items"`

	// Limit is how many custom domains this instance may have (its plan's
	// MaxDomains); Used is how many it has that are not removed.
	Limit int `json:"limit"`
	Used  int `json:"used"`

	// Disabled says the platform has not switched domains on at all, which an
	// empty list alone does not.
	Disabled bool `json:"domains_disabled,omitempty"`
	// Unsupported says this bot's product has no public web page, so it has
	// no address at all.
	Unsupported bool `json:"domains_unsupported,omitempty"`
}

// ── edge ───────────────────────────────────────────────────────────────────

// EdgeHostRequest is the edge asking about one host it has just been sent.
type EdgeHostRequest struct {
	Caller Caller `json:"caller"`
	Host   string `json:"host"`
}

// Validate checks the request.
func (r EdgeHostRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Host == "" || len(r.Host) > 253 {
		return fmt.Errorf("creatorv1: host is required")
	}
	return nil
}

// EdgeAllow is the answer to "may I obtain a certificate for this host".
// True only for an active custom domain whose DNS points at the edge right
// now, or a default subdomain of a live instance (edge DESIGN §۴–§۵).
type EdgeAllow struct {
	Allowed bool `json:"allowed"`
}

// EdgeRoute says where a host's requests go. Found is false for a host no
// live instance answers on; the edge then refuses the request.
type EdgeRoute struct {
	Found    bool   `json:"found"`
	Host     string `json:"host"`
	Instance string `json:"instance,omitempty"`
	Server   string `json:"server,omitempty"`

	// Upstream is the instance's PublicUpstream as its agent reported it,
	// e.g. http://inst-<hash>:8082. Internal network only.
	Upstream string `json:"upstream,omitempty"`

	// Canonical is the instance's PublicURL, so the edge can redirect or
	// set headers consistently.
	Canonical string `json:"canonical,omitempty"`
}

// ── renewal ────────────────────────────────────────────────────────────────

// RenewalRequest turns automatic renewal off or on for one instance. Only its
// owner may (User is required).
type RenewalRequest struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`
}

// Validate checks the request's shape.
func (r RenewalRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must look like user:<telegram id>")
	case r.Instance == "":
		return fmt.Errorf("creatorv1: instance is required")
	}
	return nil
}

// ReconciliationsRequest asks for past reconciliation runs, newest first.
// Operator only.
type ReconciliationsRequest struct {
	Caller Caller `json:"caller"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

// ReconciliationList is a page of runs. Total counts every stored run.
type ReconciliationList struct {
	Items []Reconcile `json:"items"`
	Total int         `json:"total"`
	// Watching is false when the deposit watcher is not configured.
	Watching bool `json:"watching"`
}
