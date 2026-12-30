// Package saga runs purchases to an end.
//
// A purchase spends money in one service and creates a thing in another, and
// there is no transaction spanning the two. What there is instead is a state
// machine whose every step is safe to repeat, and a loop that keeps asking each
// unfinished purchase what it needs next until it needs nothing.
//
// # The rule the whole thing rests on
//
// Every command this package sends carries a key derived from the purchase id
// (purchase.HoldKey, CaptureKey, ReleaseKey, ProvisionKey). A step that is
// redone therefore sends a byte-identical request, and the receiving service
// replays its original answer instead of doing the work twice. Nothing here
// generates a key, a hold id, an instance id or a subscription id at random. If
// any of them were random, a runner that crashed between sending a command and
// recording that it sent it would charge the buyer a second time on resume.
//
// # Why the order of operations is what it is
//
// State is written before the command it authorises, not after. Going into
// provisioning pins the server *and then* the request goes out. The other order
// — send, then record — means a crash in between loses the placement, and a
// resumed runner would choose a machine again and could legitimately choose a
// different one, leaving a container running that nothing is billed for and
// nothing will tear down.
//
// The consequence is that a purchase can be in provisioning with no request
// ever sent. That is handled by sending it again: it is idempotent, and
// re-sending something that already arrived costs a round trip, while not
// sending it costs a customer their purchase.
//
// # What "abandon" means
//
// A purchase that has sat unfinished past the limit is money held and not
// settled, which is worse for the buyer than either outcome: they can neither
// use the thing nor spend the funds. Abandoning one always releases first and
// marks it ended second, and the release is sent whether or not this runner
// believes a hold was ever placed — because "believes" is exactly what it has
// no reliable knowledge of, and releasing a hold that does not exist is free.
package saga

import (
	"context"
	"errors"
	"fmt"
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"log/slog"
	"time"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/subscription"
)

// Store is the slice of creator's storage this runner needs.
//
// Declared here, by the consumer, so that the runner can be tested against
// twenty lines of fake and so that adding a method to the store does not widen
// what this package is allowed to do.
type Store interface {
	Unfinished(ctx context.Context, limit int) ([]purchase.Purchase, error)

	// Stuck reports purchases that have sat unfinished longer than the limit,
	// measured by the database's clock rather than this process's.
	//
	// That is not a detail. updated_at is written by the database, and every
	// replica of this runner has its own idea of the time. Comparing a
	// timestamp from one machine against the clock of another means a runner
	// whose clock runs fast abandons purchases that are perfectly healthy, and
	// one whose clock runs slow never abandons anything. Asking the machine
	// that wrote the timestamp is the only comparison that holds.
	Stuck(ctx context.Context, olderThan time.Duration) ([]purchase.Purchase, error)

	Offer(ctx context.Context, plan catalog.PlanID) (catalog.Offer, error)
	Advance(ctx context.Context, from purchase.State, p purchase.Purchase) (purchase.Purchase, error)
	CompleteWith(ctx context.Context, p purchase.Purchase, sub subscription.Subscription, inst instance.Instance, defaultHost string) (purchase.Purchase, error)
	Servers(ctx context.Context) ([]placement.Server, error)

	// Renewals.
	Subscription(ctx context.Context, id subscription.ID) (subscription.Subscription, error)
	Renew(ctx context.Context, p purchase.Purchase, sub subscription.Subscription) (purchase.Purchase, error)
}

// Config is what a runner needs to know that is not code.
type Config struct {
	// Revenue is the party captured funds go to.
	//
	// One account, not a split. Creator does not know what share belongs to
	// whom and must not learn: revenue-service owns that question (CB-04).
	// Capturing to a single platform account and letting revenue-service
	// divide it afterwards keeps the split in one place, where it can change
	// without touching the purchase path.
	Revenue string

	// StuckAfter is how long a purchase may sit unfinished before the runner
	// stops waiting and releases the money.
	//
	// It is a trade, not a constant of nature: too short and a slow
	// provisioner loses customers their purchases; too long and a buyer's funds
	// sit frozen. It is configuration because the right answer depends on how
	// long provisioning actually takes in this fleet.
	StuckAfter time.Duration

	// MaxSilence is how long a server may go unheard-from before placement
	// stops considering it. A server nobody has heard from is not a server with
	// free capacity.
	MaxSilence time.Duration

	// Region and MemoryMB are the service-wide defaults for placement. A plan's
	// Region and a version's MemoryMB, when set, take precedence: they are
	// per-product facts, these are only what an unset product falls back to.
	Region   string
	MemoryMB int64

	// BotsDomain, when set, gives every instance a default subdomain
	// <slug>.<BotsDomain>, derived from the purchase id and DomainSalt. It is
	// sent as the provision request's PublicURL and recorded when the purchase
	// completes. Empty turns the whole thing off.
	BotsDomain string
	// BotsDomainNow, when set, replaces BotsDomain with what it is now.
	BotsDomainNow func() string
	// Egress, when set, is how a new instance reaches the outside. An error
	// means it cannot be told, so nothing is asked for yet.
	Egress     func(ctx context.Context, instance, product, version string) (*agentv1.Egress, error)
	DomainSalt []byte
	// DomainProducts are the products that get such an address.
	DomainProducts domains.Products
}

func (c Config) withDefaults() Config {
	if c.StuckAfter <= 0 {
		c.StuckAfter = 15 * time.Minute
	}
	if c.MaxSilence <= 0 {
		c.MaxSilence = time.Minute
	}
	return c
}

// Runner drives purchases forward.
type Runner struct {
	store  Store
	wallet purchase.Wallet
	prov   purchase.Provisioner
	now    func() time.Time
	cfg    Config
	log    *slog.Logger
}

// New builds a runner.
func New(
	store Store,
	wallet purchase.Wallet,
	prov purchase.Provisioner,
	now func() time.Time,
	cfg Config,
	log *slog.Logger,
) (*Runner, error) {
	switch {
	case store == nil || wallet == nil || prov == nil:
		return nil, fmt.Errorf("saga: a store, a wallet and a provisioner are all required")
	case now == nil:
		return nil, fmt.Errorf("saga: a clock is required")
	case cfg.Revenue == "":
		// Defaulting this would mean money quietly landing somewhere nobody
		// chose, which is the one kind of bug that does not announce itself.
		return nil, fmt.Errorf("saga: a revenue account is required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Runner{store: store, wallet: wallet, prov: prov, now: now, cfg: cfg.withDefaults(), log: log}, nil
}

// ── the loop ───────────────────────────────────────────────────────────────

// Sweep ends the purchases that have waited too long, then moves every other
// unfinished one a step.
//
// It returns how many purchases it touched. A step that fails is logged and the
// sweep carries on: one purchase whose wallet call timed out must not stop the
// other forty from progressing.
//
// Abandonment goes first, and it is the database that decides which purchases
// qualify. Doing it here rather than inside Advance is what keeps the two
// clocks apart: the runner never compares a timestamp the database wrote
// against its own idea of the time.
func (r *Runner) Sweep(ctx context.Context, limit int) (int, error) {
	stuck, err := r.store.Stuck(ctx, r.cfg.StuckAfter)
	if err != nil {
		return 0, err
	}
	unended := map[purchase.ID]bool{}
	for _, p := range stuck {
		if err := ctx.Err(); err != nil {
			return len(stuck), err
		}
		why := fmt.Sprintf("gave up after %s without an answer", r.cfg.StuckAfter)
		if _, err := r.abandon(ctx, p, why); err != nil {
			unended[p.ID] = true
			r.log.Error("purchase could not be abandoned",
				"purchase", p.ID, "state", p.State, "err", err)
		}
	}

	// Read the open set after abandoning, so the ones just ended are gone from
	// it. The ones that could not be ended are still here, and get a normal
	// step — harmless, and occasionally it is what unsticks them.
	open, err := r.store.Unfinished(ctx, limit)
	if err != nil {
		return len(stuck), err
	}
	for _, p := range open {
		if err := ctx.Err(); err != nil {
			return len(stuck) + len(open), err
		}
		if unended[p.ID] {
			// Abandoning failed this pass (the hold may be released already);
			// do not move it forward in the same pass. The next one retries.
			continue
		}
		if _, err := r.Advance(ctx, p); err != nil {
			r.log.Error("purchase did not advance",
				"purchase", p.ID, "state", p.State, "err", err)
		}
	}
	n, oerr := r.SweepOrders(ctx, limit)
	if oerr != nil {
		r.log.Error("package orders sweep failed", "err", oerr)
	}
	return len(stuck) + len(open) + n, nil
}

// Advance moves one purchase as far as it can go right now.
//
// "As far as it can" is usually one step. A purchase waiting on a provisioner
// is left exactly where it is — that is not a failure, it is the answer.
//
// It never gives up on a purchase. Deciding that one has waited long enough is
// Sweep's job, because it depends on a clock this method has no business
// reading.
func (r *Runner) Advance(ctx context.Context, p purchase.Purchase) (purchase.Purchase, error) {
	if p.State.IsTerminal() {
		return p, nil
	}

	switch p.Next() {
	case purchase.ActionPlaceHold:
		return r.placeHold(ctx, p)
	case purchase.ActionProvision:
		return r.provision(ctx, p)
	case purchase.ActionSettle:
		return r.settle(ctx, p)
	default:
		return p, nil
	}
}

// ── step one: reserve the price ────────────────────────────────────────────

func (r *Runner) placeHold(ctx context.Context, p purchase.Purchase) (purchase.Purchase, error) {
	if p.Free {
		// Nothing to hold. The state still passes through "held" so that
		// the rest of the saga is the same saga; only the wallet is skipped.
		held, err := p.Held(r.now())
		if err != nil {
			return p, err
		}
		return r.store.Advance(ctx, purchase.StateRequested, held)
	}
	err := r.wallet.PlaceHold(ctx, p.HoldKey(), p.HoldID(), string(p.User), p.Price)
	switch {
	case err == nil:
		held, err := p.Held(r.now())
		if err != nil {
			return p, err
		}
		return r.store.Advance(ctx, purchase.StateRequested, held)

	case errors.Is(err, purchase.ErrInsufficientFunds):
		// Not a malfunction. The buyer cannot afford it, which is one of the
		// normal answers to asking to buy something, and nothing was moved.
		refused, rerr := p.Refused("your balance does not cover this purchase", r.now())
		if rerr != nil {
			return p, rerr
		}
		return r.store.Advance(ctx, purchase.StateRequested, refused)

	default:
		// Anything else — the wallet is down, the call timed out, a reply came
		// back that this client does not understand. The purchase stays in
		// requested and is tried again, because the key is derived and a
		// repeat is a replay. If it never recovers, the staleness check above
		// abandons it, which releases whatever may have been held.
		return p, fmt.Errorf("saga: purchase %q: placing the hold: %w", p.ID, err)
	}
}

// ── step two: ask for the instance ─────────────────────────────────────────

func (r *Runner) provision(ctx context.Context, p purchase.Purchase) (purchase.Purchase, error) {
	offer, err := r.offerFor(ctx, p)
	if err != nil {
		return p, fmt.Errorf("saga: purchase %q: reading the offer: %w", p.ID, err)
	}

	servers, err := r.store.Servers(ctx)
	if err != nil {
		return p, fmt.Errorf("saga: purchase %q: reading the fleet: %w", p.ID, err)
	}
	chosen, err := placement.Choose(servers, r.requirements(offer), r.now(), r.cfg.MaxSilence)
	if err != nil {
		// No capacity is not the buyer's fault and not a permanent answer. The
		// purchase waits; if capacity never arrives, staleness ends it and the
		// money goes back.
		return p, fmt.Errorf("saga: purchase %q: placing: %w", p.ID, err)
	}

	// Record the placement before acting on it. The other order loses the
	// chosen machine to a crash, and a resumed runner choosing again could
	// pick a different one — two containers for one purchase, neither billed.
	moved, err := p.Provisioning(p.InstanceID(), string(chosen.ID), r.now())
	if err != nil {
		return p, err
	}
	stored, err := r.store.Advance(ctx, purchase.StateHeld, moved)
	if err != nil {
		return p, err
	}

	if err := r.ask(ctx, stored, offer); err != nil {
		// The purchase is in provisioning with no request sent. That is
		// recoverable: the next pass re-sends it, with the same key and the
		// same server, because both are now stored.
		return stored, err
	}
	return stored, nil
}

// requirements are what the offer needs from its host: the version's memory
// and the plan's region, each falling back to the service default when unset.
// The image is always required, since agentmanager never pulls one.
func (r *Runner) requirements(offer catalog.Offer) placement.Requirements {
	req := placement.Requirements{
		Free:        offer.Plan.Free,
		Tags:        offer.Plan.ServerTags,
		Region:      r.cfg.Region,
		MemoryMB:    r.cfg.MemoryMB,
		ArtifactRef: offer.Version.ArtifactRef,
	}
	if offer.Plan.Region != "" {
		req.Region = offer.Plan.Region
	}
	if offer.Version.MemoryMB > 0 {
		req.MemoryMB = offer.Version.MemoryMB
	}
	return req
}

// ask sends the provision request. It is separate because settle sends it too:
// a purchase found in provisioning may be one whose request never left.
func (r *Runner) ask(ctx context.Context, p purchase.Purchase, offer catalog.Offer) error {
	var egress *agentv1.Egress
	if r.cfg.Egress != nil {
		var err error
		if egress, err = r.cfg.Egress(ctx, p.Instance, offer.Product.Slug, offer.Version.Version); err != nil {
			return fmt.Errorf("saga: purchase %q: choosing its way out: %w", p.ID, err)
		}
	}
	err := r.prov.Provision(ctx, p.ProvisionKey(), purchase.ProvisionRequest{
		Egress:        egress,
		InstanceID:    p.Instance,
		ServerID:      p.Server,
		ArtifactRef:   offer.Version.ArtifactRef,
		Owner:         string(p.User),
		Product:       offer.Product.Slug,
		Version:       offer.Version.Version,
		Subscription:  string(p.SubscriptionID()),
		Settings:      p.Settings,
		Free:          offer.Plan.Free,
		PlatformSlots: defaultPlatformSlots(offer.Plan),
		Title:         p.Title,
		PublicURL:     domains.PublicURL(r.defaultHost(p, offer)),
		// The same number placement checked the server against, so the limit
		// the container gets is the one the host was chosen to fit.
		MemoryMB: r.requirements(offer).MemoryMB,
	})
	if err != nil {
		return fmt.Errorf("saga: purchase %q: asking for the instance: %w", p.ID, err)
	}
	return nil
}

// defaultHost is the instance's default subdomain, or "" when custom domains
// are off or the product has no web page. A pure function of the purchase id,
// its product and the configuration, so the provision request, and the row
// written at completion, never disagree and a resumed saga re-sends the request
// it sent before.
func (r *Runner) defaultHost(p purchase.Purchase, offer catalog.Offer) string {
	base := r.cfg.BotsDomain
	if r.cfg.BotsDomainNow != nil {
		base = r.cfg.BotsDomainNow()
	}
	if base == "" || !r.cfg.DomainProducts.Serves(offer.Product.Slug) {
		return ""
	}
	return domains.DefaultHost(r.cfg.DomainSalt, string(p.ID), base)
}

// ── step three: settle ─────────────────────────────────────────────────────

func (r *Runner) settle(ctx context.Context, p purchase.Purchase) (purchase.Purchase, error) {
	offer, err := r.offerFor(ctx, p)
	if err != nil {
		return p, fmt.Errorf("saga: purchase %q: reading the offer: %w", p.ID, err)
	}
	if p.Kind == purchase.KindRenewal {
		return r.renew(ctx, p, offer)
	}

	st, err := r.prov.Status(ctx, p.Server, p.Instance)
	if err != nil {
		return p, fmt.Errorf("saga: purchase %q: asking after the instance: %w", p.ID, err)
	}

	switch st.Observed {
	case instance.ObservedRunning:
		return r.complete(ctx, p, offer, st)

	case instance.ObservedFailed, instance.ObservedGone:
		reason := st.Reason
		if reason == "" {
			reason = "the instance could not be started"
		}
		return r.abandon(ctx, p, reason)

	case instance.ObservedUnknown:
		// The provisioner has never heard of it, which for a purchase in this
		// state means the request did not arrive. Send it again; it is keyed,
		// so a request that did arrive and is merely slow to show up costs
		// nothing.
		if err := r.ask(ctx, p, offer); err != nil {
			return p, err
		}
		return p, nil

	default:
		// Still coming up. Waiting is the correct action; staleness is what
		// eventually decides it has waited long enough.
		return p, nil
	}
}

// errHoldLost marks a capture that can never succeed because the hold was
// released (or settled for another amount) before it was taken.
var errHoldLost = errors.New("saga: the hold was settled without being captured")

// capture takes the money. If this succeeds and the write after it does not,
// the next pass captures again with the same key and the wallet replays — so
// the buyer is charged once whatever happens. Writing first and capturing
// second would hand someone a running instance nobody paid for.
func (r *Runner) capture(ctx context.Context, p purchase.Purchase) error {
	if p.Free {
		return nil
	}
	if err := r.wallet.Capture(ctx, p.CaptureKey(), p.HoldID(), r.cfg.Revenue, p.Price); err != nil {
		if errors.Is(err, payclient.ErrHoldSettled) {
			// The wallet replays a capture of an already-captured hold with
			// success, so "settled" here means the hold was NOT captured for
			// this amount: it was released (abandon, expiry, an operator).
			// Granting now would hand over the product unpaid.
			r.log.Error("capture refused: the hold was settled without a capture; not granting",
				"purchase", p.ID, "err", err)
			return errHoldLost
		}
		return fmt.Errorf("saga: purchase %q: capturing: %w", p.ID, err)
	}
	return nil
}

// renew is the whole settle step for a renewal: capture, then extend the
// term in one transaction with the purchase's completion.
func (r *Runner) renew(ctx context.Context, p purchase.Purchase, offer catalog.Offer) (purchase.Purchase, error) {
	sub, err := r.store.Subscription(ctx, p.Renews)
	if err != nil {
		return p, fmt.Errorf("saga: purchase %q: reading subscription %q: %w", p.ID, p.Renews, err)
	}
	now := r.now()
	next, err := sub.Renew(offer.Plan, now)
	if err != nil {
		// The subscription can no longer be renewed (cancelled meanwhile,
		// plan archived). Money back, purchase ended.
		return r.abandon(ctx, p, err.Error())
	}
	// Renewing buys time, not a release: the version is the customer's
	// (UPGRADE-CHOICE.md R3), so next.Version stays what it was.
	if err := r.capture(ctx, p); err != nil {
		if errors.Is(err, errHoldLost) {
			return r.abandon(ctx, p, "the hold was released before the payment was taken")
		}
		return p, err
	}
	done, err := p.Completed(sub.ID, now)
	if err != nil {
		return p, err
	}
	return r.store.Renew(ctx, done, next)
}

func (r *Runner) complete(ctx context.Context, p purchase.Purchase, offer catalog.Offer, st purchase.Status) (purchase.Purchase, error) {
	if err := r.capture(ctx, p); err != nil {
		if errors.Is(err, errHoldLost) {
			return r.abandon(ctx, p, "the hold was released before the payment was taken")
		}
		return p, err
	}

	now := r.now()
	sub, err := r.startSubscription(ctx, p, offer, now)
	if err != nil {
		if errors.Is(err, errPackageGone) {
			return r.abandon(ctx, p, "the package ended before the bot was ready")
		}
		return p, err
	}
	inst, err := instance.New(instance.ID(p.Instance), sub.ID, offer.Product.ID, p.Version, now)
	if err != nil {
		return p, err
	}
	if inst, err = inst.PlaceOn(instance.ServerID(p.Server), now); err != nil {
		return p, err
	}
	// The observation carries the observer's time, not ours: later reports
	// come from the agent's clock and the store drops any older than the one
	// held, so stamping creator's clock here (possibly ahead) would make the
	// first real heartbeats vanish. Only a provisioner that gave no time falls
	// back to ours.
	observedAt := st.ObservedAt
	if observedAt.IsZero() {
		observedAt = now
	}
	if inst, err = inst.Report(instance.ObservedRunning, "", observedAt); err != nil {
		return p, err
	}
	inst.Title, inst.Username, inst.AdminURL = p.Title, p.Username, st.AdminURL
	inst.PublicUpstream = st.PublicUpstream
	inst.Free, inst.PlatformSlots = offer.Plan.Free, defaultPlatformSlots(offer.Plan)
	done, err := p.Completed(sub.ID, now)
	if err != nil {
		return p, err
	}
	if p.Package != "" {
		return r.packages().CompletePackageBot(ctx, done, sub, inst, r.defaultHost(p, offer))
	}
	return r.store.CompleteWith(ctx, done, sub, inst, r.defaultHost(p, offer))
}

// ── ending a purchase that will not finish ─────────────────────────────────

// abandon releases the money, tears down whatever was asked for, and marks the
// purchase ended — in that order.
//
// The release goes first, and it is sent regardless of what this runner
// believes about whether a hold exists. A hold that was never placed refuses
// the release harmlessly; a hold that exists and is never released is a
// customer's balance frozen indefinitely. The asymmetry is the whole argument.
//
// The release is also what *proves* this purchase was not paid for. That is why
// teardown comes after it and not before: a release that answers "already
// captured" means the buyer has been charged, and a runner that had already
// destroyed the container would have taken someone's money and then deleted the
// thing they bought. Tearing down second costs nothing and makes that
// impossible.
func (r *Runner) abandon(ctx context.Context, p purchase.Purchase, why string) (purchase.Purchase, error) {
	if p.Free {
		// No money was ever held; nothing to release.
	} else if err := r.wallet.Release(ctx, p.ReleaseKey(), p.HoldID()); err != nil {
		switch {
		case errors.Is(err, payclient.ErrHoldNotFound):
			// Nothing was ever held. Expected for a purchase abandoned before
			// the hold landed, and the reason this call is unconditional.
		case errors.Is(err, payclient.ErrHoldSettled):
			// Captured already. The purchase is further along than this runner
			// thought — ending it as failed would be a lie, and tearing its
			// instance down would destroy something a customer paid for. Leave
			// everything alone and let the next pass see the real state.
			return p, fmt.Errorf("saga: purchase %q: refusing to abandon a hold that was already captured", p.ID)
		default:
			// The money is the part that must not be left hanging. Do not
			// write a terminal state over a release that may not have
			// happened — a failed purchase whose funds are still held is a
			// purchase nothing will ever come back to.
			return p, fmt.Errorf("saga: purchase %q: releasing: %w", p.ID, err)
		}
	}

	if p.Instance != "" {
		if err := r.prov.Teardown(ctx, p.TeardownKey(), p.Server, p.Instance); err != nil {
			// Worth saying loudly and worth carrying on: the money is already
			// back, and a container left behind is a leak an operator can find
			// — whereas refusing to end the purchase here would leave it to be
			// abandoned again on every future pass.
			r.log.Error("could not tear down the instance of an abandoned purchase",
				"purchase", p.ID, "instance", p.Instance, "err", err)
		}
	}

	ended, err := endState(p, why, r.now())
	if err != nil {
		return p, err
	}
	return r.store.Advance(ctx, p.State, ended)
}

// defaultPlatformSlots is how many platform buttons a fresh instance carries:
// one on a free plan (the main sponsor), none on a paid one. An operator can
// change it per instance afterwards; this is only the starting point.
func defaultPlatformSlots(plan catalog.Plan) int {
	if plan.Free {
		return 1
	}
	return 0
}

// endState picks the terminal state a purchase can actually reach from where it
// is. From requested the only way out is refused; from held or provisioning it
// is failed. Both mean the same thing here — nothing was charged.
func endState(p purchase.Purchase, why string, at time.Time) (purchase.Purchase, error) {
	if p.State == purchase.StateRequested {
		return p.Refused(why, at)
	}
	return p.Failed(why, at)
}
