// Package api answers creator's contract, `svc.v1.creator.*`.
//
// It is the surface the hub's console and platform admin talk to. Like the
// wallet's walletapi, nothing here imports NATS: a handler takes a decoded
// request and returns a decoded reply, and cmd/creatord does the wiring.
//
// # What it decides, and what it does not
//
// It decides whether the caller is a service creator trusts, and for the
// operator subjects whether that service is an operator (auth). It does not
// decide which person is a platform admin: the hub knows its Telegram users;
// creator knows services. A buyer is whoever the caller says (`user:<id>`),
// which is exactly why the caller must be trusted (REVIEW §3.8).
//
// A purchase here is created and given one push. The push is the saga's first
// step — the hold, or nothing for a free plan — so the console sees "held" or
// "refused: insufficient funds" in the reply rather than a minute later. If the
// push fails (wallet down), the purchase stays requested and the sweep loop
// carries it; the reply is still the purchase, in whatever state it reached.
//
// # Idempotency
//
// A purchase id is derived from the buyer and the caller's key, so a form
// submitted twice creates one purchase and the second call returns it. That
// is the only way a console can safely retry a request whose answer timed out.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/capacity"
	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// Store is the slice of creator's storage this API needs.
type Store interface {
	AdminCatalog(context.Context) ([]creatorv1.AdminCatalogProduct, error)
	CreateCatalogPlan(context.Context, catalog.Plan) error
	SetCatalogVisibility(context.Context, string, string, bool) error
	RecordBotStart(context.Context, string, creatorv1.TelegramProfile, time.Time) error
	Rollouts
	VersionAdmin
	TokenSwaps

	AdminUsers(context.Context, string, int, int) (creatorv1.AdminUserList, error)
	AdminUser(context.Context, string) (creatorv1.AdminUserSummary, error)
	RecordOperatorCredit(context.Context, store.OperatorCredit) (store.OperatorCredit, error)
	FinishOperatorCredit(context.Context, string) (time.Time, error)
	GrantOperatorPanel(context.Context, creatorv1.AdminUserPanelRequest) error
	HasOperatorPanelGrant(context.Context, creatorv1.AdminUserPanelRequest) (bool, error)

	Offers(ctx context.Context) ([]catalog.Offer, error)
	Offer(ctx context.Context, plan catalog.PlanID) (catalog.Offer, error)
	Plan(ctx context.Context, id catalog.PlanID) (catalog.Plan, error)
	Product(ctx context.Context, id catalog.ProductID) (catalog.Product, error)

	Begin(ctx context.Context, p purchase.Purchase) error
	Purchase(ctx context.Context, id purchase.ID) (purchase.Purchase, error)
	PurchasesFor(ctx context.Context, user subscription.UserID, limit int) ([]purchase.Purchase, error)
	InFlightFor(ctx context.Context, user subscription.UserID, plan catalog.PlanID) (purchase.Purchase, bool, error)
	LiveBotsOfPlan(ctx context.Context, user subscription.UserID, plan catalog.PlanID) (int, error)
	AllPurchases(ctx context.Context, f store.PurchaseFilter, limit, offset int) ([]purchase.Purchase, int, error)

	InstancesFor(ctx context.Context, user subscription.UserID) ([]store.Owned, error)
	Owned(ctx context.Context, id instance.ID) (store.Owned, error)
	AllInstances(ctx context.Context, f store.InstanceFilter, limit, offset int) ([]store.Owned, int, error)
	CancelRenewal(ctx context.Context, id subscription.ID, now time.Time) (bool, error)
	ResumeRenewal(ctx context.Context, id subscription.ID, now time.Time) (bool, error)
	SetPlatformSlots(ctx context.Context, id instance.ID, n int) (instance.Instance, error)

	Servers(ctx context.Context) ([]placement.Server, error)
	SetServerPolicy(ctx context.Context, id, operator string, paused *bool, capacity *int, role *string, reason string) error
	SetServerTags(ctx context.Context, id, operator string, tags *[]string, acceptUntagged *bool, reason string) error
	Utilisation(ctx context.Context, maxSilence time.Duration) (used, capacity int64, err error)
	Counts(ctx context.Context) (store.Counts, error)
	Reports(ctx context.Context, now time.Time, days int) (creatorv1.Reports, error)

	RequestTopup(ctx context.Context, user subscription.UserID, amount moneyv1.Positive, method, reference string) (store.Topup, error)
	TopupsFor(ctx context.Context, user subscription.UserID, limit int) ([]store.Topup, error)
	Topups(ctx context.Context, f store.TopupFilter, limit, offset int) ([]store.Topup, int, error)
	Topup(ctx context.Context, id int64) (store.Topup, error)
	DecideTopup(ctx context.Context, id int64, approve bool, by, note string) (store.Topup, error)
	ClaimTopup(ctx context.Context, id int64, source string) (store.Topup, error)
	ReleaseTopup(ctx context.Context, id int64, note string) (store.Topup, error)

	TonDeposits(ctx context.Context, f store.DepositFilter, limit, offset int) ([]store.DepositRow, int, error)
	LastTonReconciliation(ctx context.Context) (store.TonReconciliation, bool, error)
	TonReconciliations(ctx context.Context, limit, offset int) ([]store.TonReconciliation, int, error)
}

// Runner pushes a purchase one step. It is the saga.
type Runner interface {
	Advance(ctx context.Context, p purchase.Purchase) (purchase.Purchase, error)
}

// Wallet is what a top-up approval needs: one keyed transfer.
type Wallet interface {
	Transfer(ctx context.Context, key, from, to string, amount moneyv1.Positive, reason string) error
}

// Authorizer checks callers.
type Authorizer interface {
	Service(ctx context.Context, serviceID string) bool
	Operator(ctx context.Context, serviceID string) bool
	Edge(ctx context.Context, serviceID string) bool
}

// Domains is the custom-domain lifecycle (internal/domains.Service). Optional:
// without it the domain subjects answer failed_precondition.
type Domains interface {
	Enabled() bool
	EdgeTarget() string
	Add(ctx context.Context, instance, host string) (domains.Domain, error)
	Verify(ctx context.Context, instance, host string) (domains.Domain, error)
	Remove(ctx context.Context, instance, host string) (domains.Domain, error)
	Main(ctx context.Context, instance, host string) (domains.Domain, error)
	Quota(ctx context.Context, instance string) (limit, used int, err error)
	PlanLimit(max *int) int
	ServesProduct(slug string) bool
	Serves(ctx context.Context, instance string) (bool, error)
	List(ctx context.Context, instance string) ([]domains.Domain, error)
	Allow(ctx context.Context, host string) bool
	Route(ctx context.Context, host string) (domains.Route, error)
}

// DefaultChainParty is the wallet party for the outside world's TON: the
// account chain:ton, which goes negative by exactly what was deposited.
const DefaultChainParty = "external:ton"

// Config is what the API needs to know that is not code.
type Config struct {
	// Treasury is the wallet party an approved top-up is paid from
	// ("system:treasury"). Required: money must not come from a default.
	Treasury string

	// Chain is the wallet party a TON top-up is credited from when the money
	// really arrived on chain ("external:ton", the account chain:ton).
	// Default "external:ton".
	Chain string

	// MaxSilence is how long a server may be quiet before it is left out of
	// capacity figures; the saga's value.
	MaxSilence time.Duration

	// VersionChangesPerDay is the most release changes an owner may make to
	// one bot in 24 hours (UPGRADE-CHOICE.md R7). Default 5.
	VersionChangesPerDay int

	// TokenChangesPerDay is the most times one bot may change its Telegram
	// token in 24 hours («تعویض ربات»). Default 3.
	TokenChangesPerDay int

	// Region and MemoryMB are the placement defaults the saga uses; the
	// pre-purchase capacity check must apply the same ones.
	Region   string
	MemoryMB int64
}

// API answers the contract.
type API struct {
	store  Store
	runner Runner
	wallet Wallet
	auth   Authorizer
	now    func() time.Time
	cfg    Config
	log    *slog.Logger

	domains Domains
	edges   Edges

	pkgs     Packages
	teardown Teardowner

	tonWatching bool
}

// WithTonWatching tells the deposit list whether the watcher is configured.
func (a *API) WithTonWatching(on bool) *API {
	a.tonWatching = on
	return a
}

// WithDomains turns on the domain and edge subjects.
func (a *API) WithDomains(d Domains) *API {
	a.domains = d
	return a
}

// New builds the API.
func New(s Store, r Runner, w Wallet, a Authorizer, now func() time.Time, cfg Config, log *slog.Logger) (*API, error) {
	switch {
	case s == nil || r == nil || w == nil || a == nil:
		return nil, fmt.Errorf("api: a store, a runner, a wallet and an authorizer are all required")
	case now == nil:
		return nil, fmt.Errorf("api: a clock is required")
	case cfg.Treasury == "":
		return nil, fmt.Errorf("api: a treasury party is required")
	}
	if cfg.Chain == "" {
		cfg.Chain = DefaultChainParty
	}
	if cfg.MaxSilence <= 0 {
		cfg.MaxSilence = time.Minute
	}
	if cfg.VersionChangesPerDay <= 0 {
		cfg.VersionChangesPerDay = store.DefaultVersionChangesPerDay
	}
	if cfg.TokenChangesPerDay <= 0 {
		cfg.TokenChangesPerDay = store.DefaultTokenChangesPerDay
	}
	if log == nil {
		log = slog.Default()
	}
	return &API{store: s, runner: r, wallet: w, auth: a, now: now, cfg: cfg, log: log}, nil
}

// ── faults ─────────────────────────────────────────────────────────────────

// Fault is a refusal a caller can classify without reading text; the codes
// match errors/v1 and the reasons are creator's own stable words.
type Fault struct {
	Code    string
	Reason  string
	Message string
}

func (f Fault) Error() string {
	if f.Reason != "" {
		return f.Code + " (" + f.Reason + "): " + f.Message
	}
	return f.Code + ": " + f.Message
}

// Codes.
const (
	CodeUnauthenticated    = "unauthenticated"
	CodePermissionDenied   = "permission_denied"
	CodeInvalidArgument    = "invalid_argument"
	CodeFailedPrecondition = "failed_precondition"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeUnavailable        = "unavailable"
	CodeInternal           = "internal"
)

// Reasons.
const (
	ReasonNotForSale       = "not_for_sale"
	ReasonPurchaseInFlight = "purchase_in_flight"
	ReasonNotRenewable     = "not_renewable"
	ReasonAlreadyDecided   = "already_decided"
	ReasonCrediting        = "crediting"      // reject refused: the money is moving
	ReasonWalletRefused    = "wallet_refused" // the wallet said no for good; request is pending again
	ReasonRenterDecides    = "renter_decides"
	ReasonTermOver         = "term_over"
)

func fault(code, format string, args ...any) error {
	return Fault{Code: code, Message: fmt.Sprintf(format, args...)}
}

func because(code, reason, format string, args ...any) error {
	return Fault{Code: code, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

func (a *API) service(ctx context.Context, c creatorv1.Caller) error {
	if err := c.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Service(ctx, c.ServiceID) {
		return fault(CodeUnauthenticated, "caller %q is not authorized", c.ServiceID)
	}
	return nil
}

func (a *API) edge(ctx context.Context, c creatorv1.Caller) error {
	if err := a.service(ctx, c); err != nil {
		return err
	}
	if !a.auth.Edge(ctx, c.ServiceID) {
		return fault(CodePermissionDenied, "caller %q is not the edge", c.ServiceID)
	}
	return nil
}

func (a *API) operator(ctx context.Context, c creatorv1.Caller) error {
	if err := a.service(ctx, c); err != nil {
		return err
	}
	if !a.auth.Operator(ctx, c.ServiceID) {
		return fault(CodePermissionDenied, "caller %q is not an operator", c.ServiceID)
	}
	return nil
}

// storeErr maps store errors onto faults. Anything unrecognised is internal:
// the message is logged, not sent (G-35).
func (a *API) storeErr(op string, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fault(CodeNotFound, "%s: not found", op)
	case errors.Is(err, store.ErrInvalid):
		return fault(CodeInvalidArgument, "%s: %v", op, err)
	case errors.Is(err, store.ErrStateMoved):
		return because(CodeFailedPrecondition, ReasonAlreadyDecided, "%s: already decided", op)
	case errors.Is(err, store.ErrConflict):
		return fault(CodeConflict, "%s: conflict", op)
	}
	a.log.Error("store failed", "op", op, "err", err)
	return fault(CodeInternal, "%s failed", op)
}

// ── catalogue ──────────────────────────────────────────────────────────────

// Catalog answers svc.v1.creator.catalog.
func (a *API) Catalog(ctx context.Context, req creatorv1.CatalogRequest) (creatorv1.Catalog, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Catalog{}, err
	}
	offers, err := a.store.Offers(ctx)
	if err != nil {
		return creatorv1.Catalog{}, a.storeErr("catalog", err)
	}
	servers, serr := a.store.Servers(ctx) // best effort: a failure only hides the "full" label
	out := creatorv1.Catalog{Products: []creatorv1.Product{}}
	index := map[catalog.ProductID]int{}
	for _, o := range offers {
		i, ok := index[o.Product.ID]
		if !ok {
			i = len(out.Products)
			index[o.Product.ID] = i
			out.Products = append(out.Products, creatorv1.Product{
				ID: string(o.Product.ID), Slug: o.Product.Slug, Title: o.Product.Title,
				Description: o.Product.Description, Plans: []creatorv1.Plan{},
			})
		}
		pv := planView(o.Plan, o.Version, a.planDomainLimit(o))
		if serr == nil {
			_, cerr := placement.Choose(servers, a.requirements(o), a.now(), a.silence())
			var none *placement.ErrNoCapacity
			pv.Full = errors.As(cerr, &none)
		}
		out.Products[i].Plans = append(out.Products[i].Plans, pv)
	}
	return out, nil
}

// ── purchases ──────────────────────────────────────────────────────────────

// Purchase answers svc.v1.creator.purchase.
func (a *API) Purchase(ctx context.Context, req creatorv1.PurchaseRequest) (creatorv1.Purchase, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Purchase{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, fault(CodeInvalidArgument, "%v", err)
	}
	user := subscription.UserID(req.User)
	id := derivedID("pur", req.User, req.Key)

	// The same key again is the same purchase: answer with what it became.
	if p, err := a.store.Purchase(ctx, id); err == nil {
		return a.purchaseView(ctx, p), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return creatorv1.Purchase{}, a.storeErr("purchase", err)
	}

	offer, err := a.store.Offer(ctx, catalog.PlanID(req.Plan))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return creatorv1.Purchase{}, because(CodeNotFound, ReasonNotForSale, "plan %q does not exist", req.Plan)
		}
		return creatorv1.Purchase{}, a.storeErr("purchase", err)
	}
	if err := offer.Sellable(); err != nil {
		return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonNotForSale, "%v", err)
	}
	// Before any money moves: the per-user cap, then room on a fitting server.
	if err := a.checkUserLimit(ctx, user, offer); err != nil {
		return creatorv1.Purchase{}, err
	}
	if err := a.checkRoom(ctx, offer); err != nil {
		return creatorv1.Purchase{}, err
	}
	p, err := purchase.New(id, user, offer, a.now())
	if err != nil {
		return creatorv1.Purchase{}, fault(CodeInvalidArgument, "%v", err)
	}
	p.Title, p.Username, p.Settings = strings.TrimSpace(req.Title), strings.TrimPrefix(strings.TrimSpace(req.Username), "@"), req.Settings
	return a.begin(ctx, p)
}

// begin stores a new purchase (of either kind) and pushes it once.
func (a *API) begin(ctx context.Context, p purchase.Purchase) (creatorv1.Purchase, error) {
	if err := a.store.Begin(ctx, p); err != nil {
		if errors.Is(err, store.ErrBotInUse) {
			return creatorv1.Purchase{}, because(CodeFailedPrecondition, creatorv1.ReasonBotAlreadyActive,
				"this bot already has a live instance or a purchase in flight")
		}
		if errors.Is(err, store.ErrConflict) {
			if open, ok, e := a.store.InFlightFor(ctx, p.User, p.Plan); e == nil && ok {
				return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonPurchaseInFlight,
					"purchase %s of this plan is still in progress", open.ID)
			}
		}
		return creatorv1.Purchase{}, a.storeErr("begin purchase", err)
	}
	stored, err := a.store.Purchase(ctx, p.ID)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("read purchase", err)
	}
	pushed, err := a.runner.Advance(ctx, stored)
	if err != nil {
		// Not the caller's problem: the sweep loop retries. Answer with the
		// row as it stands.
		a.log.Warn("purchase did not advance on creation; the sweep will", "purchase", p.ID, "err", err)
		pushed = stored
	}
	return a.purchaseView(ctx, pushed), nil
}

// Purchases answers svc.v1.creator.purchases.
func (a *API) Purchases(ctx context.Context, req creatorv1.ForUser) (creatorv1.PurchaseList, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.PurchaseList{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.PurchaseList{}, fault(CodeInvalidArgument, "%v", err)
	}
	list, err := a.store.PurchasesFor(ctx, subscription.UserID(req.User), 100)
	if err != nil {
		return creatorv1.PurchaseList{}, a.storeErr("purchases", err)
	}
	return a.purchaseList(ctx, list, len(list)), nil
}

// ── instances ──────────────────────────────────────────────────────────────

// Instances answers svc.v1.creator.instances.
func (a *API) Instances(ctx context.Context, req creatorv1.ForUser) (creatorv1.InstanceList, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.InstanceList{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.InstanceList{}, fault(CodeInvalidArgument, "%v", err)
	}
	owned, err := a.store.InstancesFor(ctx, subscription.UserID(req.User))
	if err != nil {
		return creatorv1.InstanceList{}, a.storeErr("instances", err)
	}
	return a.markListPackages(ctx, a.instanceList(owned, len(owned))), nil
}

// Instance answers svc.v1.creator.instance.
func (a *API) Instance(ctx context.Context, req creatorv1.InstanceRequest) (creatorv1.Instance, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Instance{}, err
	}
	if req.Instance == "" {
		return creatorv1.Instance{}, fault(CodeInvalidArgument, "instance is required")
	}
	o, err := a.owned(ctx, req.Instance, req.User)
	if err != nil {
		return creatorv1.Instance{}, err
	}
	return a.markPackage(ctx, a.instanceView(o)), nil
}

// owned reads an instance, refusing to reveal one that user does not own.
// "Not yours" and "does not exist" are the same answer on purpose.
func (a *API) owned(ctx context.Context, id, user string) (store.Owned, error) {
	o, err := a.store.Owned(ctx, instance.ID(id))
	if err != nil {
		return store.Owned{}, a.storeErr("instance", err)
	}
	if user != "" && string(o.Subscription.User) != user {
		return store.Owned{}, fault(CodeNotFound, "instance: not found")
	}
	return o, nil
}

// Renew answers svc.v1.creator.renew.
func (a *API) Renew(ctx context.Context, req creatorv1.RenewRequest) (creatorv1.Purchase, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Purchase{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, fault(CodeInvalidArgument, "%v", err)
	}
	id := derivedID("ren", req.User, req.Key)
	if p, err := a.store.Purchase(ctx, id); err == nil {
		return a.purchaseView(ctx, p), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return creatorv1.Purchase{}, a.storeErr("renew", err)
	}
	o, err := a.owned(ctx, req.Instance, req.User)
	if err != nil {
		return creatorv1.Purchase{}, err
	}
	if err := a.notInPackage(ctx, o.Instance.ID); err != nil {
		return creatorv1.Purchase{}, err
	}
	offer, err := a.store.Offer(ctx, o.Subscription.Plan)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("renew", err)
	}
	// An archived plan keeps renewing at the price it was sold at
	// (grandfathering, REVIEW §3.9); an unreleased version does not, because
	// a renewal moves the instance to what the plan sells today.
	if !offer.Version.Released {
		return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonNotForSale, "the plan's version is not released")
	}
	p, err := purchase.NewRenewal(id, o.Subscription, offer, a.now())
	if err != nil {
		return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonNotRenewable, "%v", err)
	}
	p.Title, p.Username = o.Instance.Title, o.Instance.Username
	return a.begin(ctx, p)
}

// RenewalCancel answers svc.v1.creator.renewal.cancel: "do not renew".
//
// It sets cancelled_at and nothing else; the bot keeps running to the end of
// the paid term and its grace (subscription.StateAt). Cancelling twice is not
// an error. Once the grace has ended there is nothing left to cancel.
func (a *API) RenewalCancel(ctx context.Context, req creatorv1.RenewalRequest) (creatorv1.Instance, error) {
	o, err := a.renewalTarget(ctx, req)
	if err != nil {
		return creatorv1.Instance{}, err
	}
	if err := a.notInPackage(ctx, o.Instance.ID); err != nil {
		return creatorv1.Instance{}, err
	}
	if o.Subscription.CancelledAt.IsZero() {
		if o.Instance.Desired == instance.DesiredRemoved || !a.now().Before(o.Subscription.GraceUntil) {
			return creatorv1.Instance{}, because(CodeFailedPrecondition, ReasonTermOver, "the term and its grace are over")
		}
		if _, err := a.store.CancelRenewal(ctx, o.Subscription.ID, a.now()); err != nil {
			return creatorv1.Instance{}, a.storeErr("cancel renewal", err)
		}
	}
	return a.reloaded(ctx, o.Instance.ID)
}

// RenewalResume answers svc.v1.creator.renewal.resume. It undoes a
// cancellation only while the paid term is running; after that a new renewal
// purchase is the way. Resuming an uncancelled subscription is a no-op.
func (a *API) RenewalResume(ctx context.Context, req creatorv1.RenewalRequest) (creatorv1.Instance, error) {
	o, err := a.renewalTarget(ctx, req)
	if err != nil {
		return creatorv1.Instance{}, err
	}
	if err := a.notInPackage(ctx, o.Instance.ID); err != nil {
		return creatorv1.Instance{}, err
	}
	if !o.Plan.Renewable {
		return creatorv1.Instance{}, because(CodeFailedPrecondition, ReasonNotRenewable, "plan %q is not renewable", o.Plan.ID)
	}
	if !a.now().Before(o.Subscription.ExpiresAt) {
		return creatorv1.Instance{}, because(CodeFailedPrecondition, ReasonTermOver, "the paid term is over; renew instead")
	}
	if !o.Subscription.CancelledAt.IsZero() {
		if _, err := a.store.ResumeRenewal(ctx, o.Subscription.ID, a.now()); err != nil {
			return creatorv1.Instance{}, a.storeErr("resume renewal", err)
		}
	}
	return a.reloaded(ctx, o.Instance.ID)
}

// renewalTarget checks the caller and ownership. The user is required: this is
// a customer's decision, never an operator's.
func (a *API) renewalTarget(ctx context.Context, req creatorv1.RenewalRequest) (store.Owned, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return store.Owned{}, err
	}
	if err := req.Validate(); err != nil {
		return store.Owned{}, fault(CodeInvalidArgument, "%v", err)
	}
	return a.owned(ctx, req.Instance, req.User)
}

func (a *API) reloaded(ctx context.Context, id instance.ID) (creatorv1.Instance, error) {
	o, err := a.store.Owned(ctx, id)
	if err != nil {
		return creatorv1.Instance{}, a.storeErr("instance", err)
	}
	return a.instanceView(o), nil
}

// ── top-ups ────────────────────────────────────────────────────────────────

// Topup answers svc.v1.creator.topup.
func (a *API) Topup(ctx context.Context, req creatorv1.TopupRequest) (creatorv1.Topup, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Topup{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Topup{}, fault(CodeInvalidArgument, "%v", err)
	}
	amount, err := moneyv1.NewPositive(moneyv1.Asset(req.Amount.Asset), req.Amount.Minor)
	if err != nil {
		return creatorv1.Topup{}, fault(CodeInvalidArgument, "%v", err)
	}
	t, err := a.store.RequestTopup(ctx, subscription.UserID(req.User), amount, req.Method, strings.TrimSpace(req.Reference))
	if err != nil {
		return creatorv1.Topup{}, a.storeErr("topup", err)
	}
	return topupView(t), nil
}

// Topups answers svc.v1.creator.topups.
func (a *API) Topups(ctx context.Context, req creatorv1.ForUser) (creatorv1.TopupList, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.TopupList{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.TopupList{}, fault(CodeInvalidArgument, "%v", err)
	}
	list, err := a.store.TopupsFor(ctx, subscription.UserID(req.User), 100)
	if err != nil {
		return creatorv1.TopupList{}, a.storeErr("topups", err)
	}
	return topupList(list), nil
}

// ── operator ───────────────────────────────────────────────────────────────

// AdminStats answers svc.v1.creator.admin.stats.
func (a *API) AdminStats(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.Stats, error) {
	if err := a.nilopsOr(ctx, req.Caller, a.operator); err != nil {
		return creatorv1.Stats{}, err
	}
	c, err := a.store.Counts(ctx)
	if err != nil {
		return creatorv1.Stats{}, a.storeErr("stats", err)
	}
	used, capacity, err := a.store.Utilisation(ctx, a.cfg.MaxSilence)
	if err != nil {
		return creatorv1.Stats{}, a.storeErr("stats", err)
	}
	return creatorv1.Stats{
		Instances: c.Instances, Running: c.Running, Unhealthy: c.Unhealthy, Users: c.Users,
		PurchasesToday: c.PurchasesToday, Purchases7d: c.Purchases7d, PendingTopups: c.PendingTopups,
		Servers: c.Servers, ServersDraining: c.ServersDraining,
		Capacity: int(capacity), Used: int(used),
	}, nil
}

// AdminReports answers svc.v1.creator.admin.reports: the operator's trends
// for the last 7, 30 or 90 days, computed in this service's own database.
func (a *API) AdminReports(ctx context.Context, req creatorv1.ReportsRequest) (creatorv1.Reports, error) {
	if err := a.nilopsOr(ctx, req.Caller, a.operator); err != nil {
		return creatorv1.Reports{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Reports{}, fault(CodeInvalidArgument, "%v", err)
	}
	r, err := a.store.Reports(ctx, a.now(), req.Days)
	if err != nil {
		return creatorv1.Reports{}, a.storeErr("reports", err)
	}
	return r, nil
}

// AdminInstances answers svc.v1.creator.admin.instances.
func (a *API) AdminInstances(ctx context.Context, req creatorv1.Page) (creatorv1.InstanceList, error) {
	if err := a.nilopsOr(ctx, req.Caller, a.operator); err != nil {
		return creatorv1.InstanceList{}, err
	}
	status := strings.TrimSpace(req.Status)
	if status != "" && !store.ValidHealth(status) {
		return creatorv1.InstanceList{}, fault(CodeInvalidArgument, "status %q is not a health word", status)
	}
	owned, total, err := a.store.AllInstances(ctx, store.InstanceFilter{
		Query: req.Query, Status: status, Server: req.Server, Now: a.now(), MaxAge: 2 * a.cfg.MaxSilence,
	}, req.Limit, max(0, req.Offset))
	if err != nil {
		return creatorv1.InstanceList{}, a.storeErr("instances", err)
	}
	return a.markListPackages(ctx, a.instanceList(owned, total)), nil
}

// AdminPurchases answers svc.v1.creator.admin.purchases.
func (a *API) AdminPurchases(ctx context.Context, req creatorv1.Page) (creatorv1.PurchaseList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.PurchaseList{}, err
	}
	list, total, err := a.store.AllPurchases(ctx, store.PurchaseFilter{
		Query: req.Query, State: strings.TrimSpace(req.Status),
	}, req.Limit, max(0, req.Offset))
	if err != nil {
		return creatorv1.PurchaseList{}, a.storeErr("purchases", err)
	}
	return a.purchaseList(ctx, list, total), nil
}

// AdminServers answers svc.v1.creator.admin.servers.
func (a *API) AdminServers(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.ServerList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.ServerList{}, err
	}
	servers, err := a.store.Servers(ctx)
	if err != nil {
		return creatorv1.ServerList{}, a.storeErr("servers", err)
	}
	out := creatorv1.ServerList{Items: []creatorv1.Server{}}
	for _, s := range servers {
		view := creatorv1.Server{
			ID: string(s.ID), Region: s.Region, Capacity: s.Capacity, Used: s.Used,
			MemoryFreeMB: s.MemoryFreeMB, Draining: s.Draining, PlacementPaused: s.PlacementPaused, LastSeen: s.LastSeen, Role: s.Role, AgentCapacity: s.AgentCapacity,
			CapacityOverride: s.CapacityOverride,
			Tags:             nonNilTags(s.Tags), AcceptUntagged: !s.RefuseUntagged,
		}
		a.adviseServer(&view, s)
		out.Items = append(out.Items, view)
	}
	ts := placement.TagSlots(servers, a.now(), a.silence())
	names := make([]string, 0, len(ts))
	for t := range ts {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		n := 0
		for _, s := range servers {
			for _, st := range s.Tags {
				if st == t {
					n++
				}
			}
		}
		out.TagSlots = append(out.TagSlots, creatorv1.TagSlot{Tag: t, Free: ts[t][0], Total: ts[t][1], Servers: n})
	}
	return out, nil
}

// AdminTopups answers svc.v1.creator.admin.topups.
func (a *API) AdminTopups(ctx context.Context, req creatorv1.TopupsRequest) (creatorv1.TopupList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.TopupList{}, err
	}
	list, total, err := a.store.Topups(ctx, store.TopupFilter{PendingOnly: req.PendingOnly, Query: req.Query},
		req.Limit, max(0, req.Offset))
	if err != nil {
		return creatorv1.TopupList{}, a.storeErr("topups", err)
	}
	out := topupList(list)
	out.Total = total
	return out, nil
}

// AdminTopupDecide answers svc.v1.creator.admin.topup.decide.
//
// Approval credits the wallet first and records the decision second. A crash
// between the two leaves a pending row; the retry credits again with the same
// key, which the wallet replays, and then records. The other order could
// record an approval nobody was paid for.
func (a *API) AdminTopupDecide(ctx context.Context, req creatorv1.DecideTopup) (creatorv1.Topup, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Topup{}, err
	}
	if req.ID <= 0 || req.By == "" {
		return creatorv1.Topup{}, fault(CodeInvalidArgument, "id and by are required")
	}
	t, err := a.store.Topup(ctx, req.ID)
	if err != nil {
		return creatorv1.Topup{}, a.storeErr("topup", err)
	}
	switch {
	case req.Approve && (t.State == store.TopupPending || t.State == store.TopupCrediting):
		// A crediting request is a crashed approval: this click finishes it.
	case !req.Approve && t.State == store.TopupPending:
	case !req.Approve && t.State == store.TopupCrediting:
		return creatorv1.Topup{}, a.beingCredited(t.ID)
	default:
		return creatorv1.Topup{}, because(CodeFailedPrecondition, ReasonAlreadyDecided, "top-up %d is %s", t.ID, t.State)
	}
	decided, err := a.settleTopup(ctx, t, req.Approve, req.By, strings.TrimSpace(req.Note), a.operatorSource(t))
	if err != nil {
		return creatorv1.Topup{}, err
	}
	return topupView(decided), nil
}

func (a *API) beingCredited(id int64) error {
	return because(CodeFailedPrecondition, ReasonCrediting,
		"top-up %d is being credited to the wallet and can no longer be rejected", id)
}

// ErrTopupDecided is what ApproveTopup returns for a top-up that is already
// approved or rejected. The top-up as it stands is returned with it.
var ErrTopupDecided = errors.New("api: top-up already decided")

// ErrTopupRefused is what ApproveTopup returns when the wallet refused the
// credit for good; the request is back to pending with a note.
var ErrTopupRefused = errors.New("api: the wallet refused the top-up credit")

// ApproveTopup approves a top-up exactly as an operator's approval does: it is
// the same settleTopup, with the same wallet key. The deposit watcher calls
// it, and only for a deposit it has seen on chain, so the credit is taken from
// the outside world (Config.Chain), never from the treasury. Nothing else
// credits a top-up automatically. A request already in crediting (a crashed
// approval) is finished, not refused.
func (a *API) ApproveTopup(ctx context.Context, id int64, by, note string) (store.Topup, error) {
	t, err := a.store.Topup(ctx, id)
	if err != nil {
		return store.Topup{}, err
	}
	if t.State != store.TopupPending && t.State != store.TopupCrediting {
		return t, ErrTopupDecided
	}
	decided, err := a.settleTopup(ctx, t, true, by, note, a.cfg.Chain)
	if err != nil {
		var f Fault
		if errors.As(err, &f) {
			switch f.Reason {
			case ReasonAlreadyDecided:
				if cur, rerr := a.store.Topup(ctx, id); rerr == nil {
					return cur, ErrTopupDecided
				}
			case ReasonWalletRefused:
				return t, ErrTopupRefused
			}
		}
		return store.Topup{}, err
	}
	return decided, nil
}

// permanentRefusal reports whether the wallet said no for good, as opposed to
// not answering. Only the first is allowed to give up the claim.
func permanentRefusal(err error) bool {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeInvalidArgument, errorsv1.CodeFailedPrecondition, errorsv1.CodePermissionDenied,
		errorsv1.CodeUnauthenticated, errorsv1.CodeNotFound, errorsv1.CodeAlreadyExists, errorsv1.CodeConflict:
		return true
	}
	return false
}

// settleTopup is the one place a top-up is paid.
//
// Approval is three steps, in this order, so that a reject can never end up on
// a request whose money moved:
//
//  1. claim: pending -> crediting (guarded update). From here a reject is
//     refused. A request already crediting is a crash left behind; go on.
//  2. credit the wallet with the key topup:<id>. Repeating it is a replay.
//  3. crediting -> approved.
//
// A crash after 1 or 2 leaves 'crediting'; repeating this call finishes it.
// If the wallet refuses for good, the claim is given back (pending, with a
// note); if it merely does not answer, the claim stays and the call can be
// repeated.
//
// Where the money comes from (want, then t.Source once claimed):
//   - a deposit the watcher saw on chain: the outside world (Config.Chain);
//   - an operator's click on a TON top-up requested with method "ton": also the
//     outside world, because the operator is only matching a transfer that is
//     on chain (operatorSource);
//   - everything else (card, manual, ...): the treasury, which has no chain
//     behind it.
//
// The choice is written when the claim is made and read back on every retry,
// so a retry by the other kind of approver, or after a crash, cannot switch
// accounts. A claim made before migration 0012 has none recorded and was paid
// from the treasury, so a retry keeps using it.
func (a *API) settleTopup(ctx context.Context, t store.Topup, approve bool, by, note, want string) (store.Topup, error) {
	if !approve {
		decided, err := a.store.DecideTopup(ctx, t.ID, false, by, note)
		if errors.Is(err, store.ErrStateMoved) {
			if cur, rerr := a.store.Topup(ctx, t.ID); rerr == nil && cur.State == store.TopupCrediting {
				return store.Topup{}, a.beingCredited(t.ID)
			}
		}
		if err != nil {
			return store.Topup{}, a.storeErr("decide topup", err)
		}
		return decided, nil
	}

	if want == a.cfg.Chain && t.Amount.Asset() != moneyv1.AssetTON {
		want = a.cfg.Treasury // only TON can have come from the TON chain
	}
	from := a.legacySource(t)
	if t.State == store.TopupPending {
		claimed, err := a.store.ClaimTopup(ctx, t.ID, want)
		if err != nil {
			if !errors.Is(err, store.ErrStateMoved) {
				return store.Topup{}, a.storeErr("claim topup", err)
			}
			cur, rerr := a.store.Topup(ctx, t.ID)
			if rerr != nil || cur.State != store.TopupCrediting {
				return store.Topup{}, because(CodeFailedPrecondition, ReasonAlreadyDecided, "top-up %d is already decided", t.ID)
			}
			// Another approver claimed it first; its choice of account stands.
			from = a.legacySource(cur)
		} else {
			from = a.legacySource(claimed)
		}
	}
	if err := a.wallet.Transfer(ctx, t.TransferKey(), from, string(t.User), t.Amount, "topup"); err != nil {
		if permanentRefusal(err) {
			a.log.Error("top-up credit refused by the wallet; request returned to pending", "topup", t.ID, "err", err)
			if _, rerr := a.store.ReleaseTopup(ctx, t.ID, "wallet refused the credit: "+string(errorsv1.CodeOf(err))); rerr != nil && !errors.Is(rerr, store.ErrStateMoved) {
				a.log.Error("top-up claim not released", "topup", t.ID, "err", rerr)
			}
			return store.Topup{}, because(CodeFailedPrecondition, ReasonWalletRefused, "the wallet refused the credit; the request is back to pending")
		}
		a.log.Error("top-up credit failed", "topup", t.ID, "err", err)
		return store.Topup{}, fault(CodeUnavailable, "the wallet did not accept the credit; the request stays crediting and the approval can be repeated")
	}
	decided, err := a.store.DecideTopup(ctx, t.ID, true, by, note)
	if errors.Is(err, store.ErrStateMoved) {
		// A concurrent approver finished it first: same key, same result.
		if cur, rerr := a.store.Topup(ctx, t.ID); rerr == nil && cur.State == store.TopupApproved {
			return cur, nil
		}
	}
	if err != nil {
		return store.Topup{}, a.storeErr("decide topup", err)
	}
	return decided, nil
}

// operatorSource is the account an operator's approval of t credits from when
// nobody has claimed it yet: the outside world for a TON top-up requested as a
// chain transfer, the treasury for everything else.
func (a *API) operatorSource(t store.Topup) string {
	if t.Amount.Asset() == moneyv1.AssetTON && t.Method == "ton" {
		return a.cfg.Chain
	}
	return a.cfg.Treasury
}

// legacySource is the account a claimed top-up is credited from: what was
// recorded at the claim, or the treasury for a claim that predates the record.
func (a *API) legacySource(t store.Topup) string {
	if t.Source != "" {
		return t.Source
	}
	return a.cfg.Treasury
}

// AdminDeposits answers svc.v1.creator.admin.deposits: the incoming TON
// transactions the watcher looked at, and the last reconciliation.
func (a *API) AdminDeposits(ctx context.Context, req creatorv1.DepositsRequest) (creatorv1.DepositList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.DepositList{}, err
	}
	outcome := strings.TrimSpace(req.Outcome)
	if outcome != "" && outcome != creatorv1.DepositNotCredited && outcome != creatorv1.DepositOverpaid && !store.DepositOutcomes[outcome] {
		return creatorv1.DepositList{}, fault(CodeInvalidArgument, "outcome %q is not a deposit outcome", outcome)
	}
	rows, total, err := a.store.TonDeposits(ctx, store.DepositFilter{Outcome: outcome, Query: req.Query},
		req.Limit, max(0, req.Offset))
	if err != nil {
		return creatorv1.DepositList{}, a.storeErr("deposits", err)
	}
	out := creatorv1.DepositList{Items: []creatorv1.Deposit{}, Total: total, Watching: a.tonWatching}
	for _, r := range rows {
		d := creatorv1.Deposit{
			Hash: r.TxHash, LT: r.LT, Time: time.Unix(r.UTime, 0).UTC(), Source: r.Source,
			Amount:  creatorv1.Money{Asset: string(moneyv1.AssetTON), Minor: r.Amount},
			Comment: r.Comment, TopupID: r.TopupID, Memo: r.Memo, Outcome: r.Outcome, Detail: r.Detail,
			CreatedAt: r.CreatedAt, ResolvedAt: r.ResolvedAt,
		}
		if r.Requested > 0 {
			d.Requested = &creatorv1.Money{Asset: string(moneyv1.AssetTON), Minor: r.Requested}
		}
		out.Items = append(out.Items, d)
	}
	rec, ok, err := a.store.LastTonReconciliation(ctx)
	if err != nil {
		return creatorv1.DepositList{}, a.storeErr("reconciliation", err)
	}
	if ok {
		view := reconcileView(rec)
		out.Reconcile = &view
	}
	return out, nil
}

func reconcileView(r store.TonReconciliation) creatorv1.Reconcile {
	return creatorv1.Reconcile{
		At: r.At, OnChain: r.OnChain, Credited: r.Credited, Unmatched: r.Unmatched,
		Difference: r.Difference, Shortfall: r.Shortfall, Tolerance: r.Tolerance,
		Status: r.Status, Detail: r.Detail,
	}
}

// AdminReconciliations answers svc.v1.creator.admin.reconciliations.
func (a *API) AdminReconciliations(ctx context.Context, req creatorv1.ReconciliationsRequest) (creatorv1.ReconciliationList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.ReconciliationList{}, err
	}
	runs, total, err := a.store.TonReconciliations(ctx, req.Limit, req.Offset)
	if err != nil {
		return creatorv1.ReconciliationList{}, a.storeErr("reconciliations", err)
	}
	out := creatorv1.ReconciliationList{Items: make([]creatorv1.Reconcile, 0, len(runs)), Total: total, Watching: a.tonWatching}
	for _, r := range runs {
		out.Items = append(out.Items, reconcileView(r))
	}
	return out, nil
}

// AdminSlots answers svc.v1.creator.admin.instance.slots.
func (a *API) AdminSlots(ctx context.Context, req creatorv1.SetSlots) (creatorv1.Instance, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Instance{}, err
	}
	if req.Instance == "" {
		return creatorv1.Instance{}, fault(CodeInvalidArgument, "instance is required")
	}
	// The platform owns seats only on a free bot: that is what the bot pays
	// with. On a paid bot the renter decides, in the bot's own panel, how
	// many buttons the platform may use; an operator has no say there.
	cur, err := a.store.Owned(ctx, instance.ID(req.Instance))
	if err != nil {
		return creatorv1.Instance{}, a.storeErr("instance", err)
	}
	if !cur.Instance.Free {
		return creatorv1.Instance{}, because(CodeFailedPrecondition, ReasonRenterDecides,
			"instance %s is on a paid plan; its admin decides how many buttons the platform may use", req.Instance)
	}
	if _, err := a.store.SetPlatformSlots(ctx, instance.ID(req.Instance), req.Slots); err != nil {
		return creatorv1.Instance{}, a.storeErr("set slots", err)
	}
	a.log.Info("platform buttons set", "instance", req.Instance, "slots", req.Slots, "by", req.Caller.ServiceID)
	o, err := a.store.Owned(ctx, instance.ID(req.Instance))
	if err != nil {
		return creatorv1.Instance{}, a.storeErr("instance", err)
	}
	return a.instanceView(o), nil
}

// ── ids ────────────────────────────────────────────────────────────────────

// derivedID makes a purchase id from the buyer and the caller's key. The
// same pair always yields the same id, which is what makes a retried request
// find its first attempt.
func derivedID(prefix, user, key string) purchase.ID {
	sum := sha256.Sum256([]byte(user + "\x00" + key))
	return purchase.ID(prefix + "_" + hex.EncodeToString(sum[:])[:24])
}

// adviseServer fills a server's host facts and capacity suggestion. A server
// that is silent (older than the silence window) or whose agent does not
// report host facts is shown as unknown, never as a guess.
func (a *API) adviseServer(view *creatorv1.Server, s placement.Server) {
	silence := a.cfg.MaxSilence
	if silence <= 0 {
		silence = 2 * time.Minute
	}
	fresh := !s.LastSeen.IsZero() && a.now().Sub(s.LastSeen) <= silence
	if !s.HostKnown || !fresh {
		view.SuggestedReason = capacity.Suggest(capacity.Facts{}, capacity.Params{}).Reason
		return
	}
	view.HostKnown = true
	view.MemTotalMB, view.MemAvailableMB, view.CPUCount, view.Load1, view.Load5 =
		s.MemTotalMB, s.MemAvailableMB, s.CPUCount, s.Load1, s.Load5
	sg := capacity.Suggest(capacity.Facts{Known: true, MemAvailableMB: s.MemAvailableMB,
		CPUCount: s.CPUCount, Load1: s.Load1, Bots: s.Used}, capacity.Params{})
	view.SuggestedKnown, view.SuggestedCapacity, view.SuggestedReason = sg.Known, sg.Suggested, sg.Reason
}
