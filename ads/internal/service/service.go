// Package service is the ads service's logic: answering products with
// signed seats, learning who joined where through which bot, paying
// renters daily, and the operator's and console's management surface.
// Nothing here imports NATS; cmd/adsd wires subjects to these methods.
package service

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/settle"
	"github.com/mrjvadi/ads/internal/slots"
	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// Authorizer checks callers.
type Authorizer interface {
	Service(ctx context.Context, serviceID string) bool
	Operator(ctx context.Context, serviceID string) bool
}

// Config is what the service needs that is not code.
type Config struct {
	// Key signs slot replies: the platform's private key, whose public half
	// every product holds as PRODUCT_PLATFORM_KEY.
	Key ed25519.PrivateKey

	// AdsAccount is the wallet party payouts come from; Revenue is where the
	// fee goes. Both required: money must not come from or go to a default.
	// AdsBotUsername builds a shared report's link; empty gives none.
	AdsBotUsername string
	// AdsBotName, when set, gives the username as it is now.
	AdsBotName func() string
	AdsAccount string
	Revenue    string

	// SlotsTTL is how long a signed reply is good for; RefreshAfter how old
	// creator's word about a bot may be before it is asked again.
	SlotsTTL     time.Duration
	RefreshAfter time.Duration

	// RecheckAfter is how long since a member was last seen inside before
	// the member-bot is asked again during settlement.
	RecheckAfter time.Duration

	// PublicURL is where view photos are served (https, no trailing slash).
	PublicURL string

	// ViewsPerUserDay and ViewsPerInstanceMinute are the sanity caps on one
	// bot's view reports; past them a view is flagged, not paid.
	ViewsPerUserDay        int
	ViewsPerInstanceMinute int

	// ChannelBotURL and GroupBotURL are the "add the bot" links a chat owner is shown.
	ChannelBotURL string
	GroupBotURL   string
}

func (c Config) withDefaults() Config {
	if c.SlotsTTL <= 0 {
		c.SlotsTTL = 10 * time.Minute
	}
	if c.RefreshAfter <= 0 {
		c.RefreshAfter = 5 * time.Minute
	}
	if c.RecheckAfter <= 0 {
		c.RecheckAfter = 6 * time.Hour
	}
	if c.ViewsPerUserDay <= 0 {
		c.ViewsPerUserDay = 20
	}
	if c.ViewsPerInstanceMinute <= 0 {
		c.ViewsPerInstanceMinute = 120
	}
	return c
}

// Service is the ads service.
type Service struct {
	store   *store.Store
	creator clients.Creator
	wallet  clients.Wallet
	member  clients.Member // may be nil: then stays are not re-checked
	auth    Authorizer
	now     func() time.Time
	cfg     Config
	log     *slog.Logger

	// onDecision hears every approve/reject, wherever it came from, so the
	// Telegram bot can tell the advertiser. Optional.
	onDecision func(context.Context, adsv1.Campaign)
	onEnded    func(ctx context.Context, advertiser, title, reason string) error

	// standing is the member service's view of who watches a chat; nil means
	// no campaign can ever become covered. readiness holds its recent answers
	// and onReadiness hears every transition worth telling the advertiser.
	standing    clients.Standing
	pub         clients.Publisher
	readiness   standingCache
	onReadiness func(context.Context, adsv1.Campaign, adsv1.Readiness)
	onGap       func(context.Context, Gap)

	// onLinkLimit hears that a chat ran out of invite links, and linkFull is
	// until when no more are asked of it.
	onLinkLimit func(ctx context.Context, chat int64, revoked int)
	linkMu      sync.Mutex
	linkFull    map[int64]time.Time
}

// OnDecision registers the listener for campaign decisions. Call before
// serving.
func (s *Service) OnDecision(fn func(context.Context, adsv1.Campaign)) { s.onDecision = fn }

// New builds the service.
func New(st *store.Store, cr clients.Creator, w clients.Wallet, m clients.Member, a Authorizer, now func() time.Time, cfg Config, log *slog.Logger) (*Service, error) {
	switch {
	case st == nil || cr == nil || w == nil || a == nil:
		return nil, fmt.Errorf("service: a store, a creator client, a wallet and an authorizer are required")
	case now == nil:
		return nil, fmt.Errorf("service: a clock is required")
	case len(cfg.Key) != ed25519.PrivateKeySize:
		return nil, fmt.Errorf("service: the platform private key is required to sign slot replies")
	case cfg.AdsAccount == "" || cfg.Revenue == "":
		return nil, fmt.Errorf("service: the ads account and the revenue account are required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, creator: cr, wallet: w, member: m, auth: a, now: now, cfg: cfg.withDefaults(), log: log}, nil
}

// Permanent reports a failure that trying again cannot change: the event is
// answered as handled.
func Permanent(err error) bool {
	var f Fault
	if !errors.As(err, &f) {
		return false
	}
	switch f.Code {
	case CodeInvalidArgument, CodeNotFound, CodeFailedPrecondition, CodePermissionDenied:
		return true
	}
	return false
}

// ── faults ─────────────────────────────────────────────────────────────────

// Fault is a refusal a caller can classify.
type Fault struct{ Code, Reason, Message string }

func (f Fault) Error() string { return f.Code + ": " + f.Message }

// Codes and reasons.
const (
	CodeUnauthenticated    = "unauthenticated"
	CodePermissionDenied   = "permission_denied"
	CodeInvalidArgument    = "invalid_argument"
	CodeFailedPrecondition = "failed_precondition"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeInternal           = "internal"

	ReasonUnknownBot      = "unknown_bot"
	ReasonOperatorDecides = "operator_decides"
	ReasonNotHeld         = "not_held"
)

func fault(code, format string, args ...any) error {
	return Fault{Code: code, Message: fmt.Sprintf(format, args...)}
}

func (s *Service) storeErr(op string, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fault(CodeNotFound, "%s: not found", op)
	case errors.Is(err, store.ErrConflict):
		return fault(CodeConflict, "%s: conflict", op)
	case errors.Is(err, store.ErrInvalid):
		return fault(CodeInvalidArgument, "%s: %v", op, err)
	}
	s.log.Error("store failed", "op", op, "err", err)
	return fault(CodeInternal, "%s failed", op)
}

// ── the product side: seats ────────────────────────────────────────────────

// Slots answers svc.v1.sponsor.slots: which sponsors this bot shows, signed.
//
// Products carry no key: the request is trusted as far as "this instance
// asks about itself", and the reply is signed for that instance, so a
// product that asked for another bot's seats would get an answer its own
// verification rejects.
func (s *Service) Slots(ctx context.Context, req sponsorv1.SlotsRequest) (sponsorv1.SlotsReply, error) {
	if err := req.Validate(); err != nil {
		return sponsorv1.SlotsReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	inst, err := s.instance(ctx, req.Instance)
	if err != nil {
		return sponsorv1.SlotsReply{}, err
	}
	if inst.Offered != req.OfferedSlots {
		inst.Offered = req.OfferedSlots
		if err := s.store.UpsertInstance(ctx, inst); err != nil {
			return sponsorv1.SlotsReply{}, s.storeErr("instance", err)
		}
	}
	owned, offered, blocked, err := s.seatBudget(ctx, inst, req)
	if err != nil {
		return sponsorv1.SlotsReply{}, err
	}
	campaigns, err := s.store.Campaigns(ctx)
	if err != nil {
		return sponsorv1.SlotsReply{}, s.storeErr("campaigns", err)
	}
	seats, err := s.linkedSeats(ctx, req.Instance, owned, offered, campaigns)
	if err != nil {
		return sponsorv1.SlotsReply{}, err
	}
	placements := make([]store.Placement, 0, len(seats))
	out := sponsorv1.Slots{Instance: req.Instance, ExpiresAt: s.now().Add(s.cfg.SlotsTTL), PlatformSlots: owned, Slots: []sponsorv1.Slot{}}
	for _, seat := range seats {
		placements = append(placements, store.Placement{Seat: seat.Index, ChatID: seat.ChatID, Kind: seat.Kind})
		out.Slots = append(out.Slots, seat.Slot)
	}
	if err := s.store.SetPlacements(ctx, req.Instance, placements); err != nil {
		return sponsorv1.SlotsReply{}, s.storeErr("placements", err)
	}
	if !blocked {
		out.Slots = append(out.Slots, s.viewSlots(req.Instance, campaigns)...)
	}
	reply, err := sponsorv1.Sign(s.cfg.Key, out)
	if err != nil {
		return sponsorv1.SlotsReply{}, fault(CodeInternal, "sign: %v", err)
	}
	return reply, nil
}

// instance reads a bot, asking creator when it is unknown or stale. A bot
// creator does not know is refused: the platform does not put sponsors on
// something it did not rent out.
func (s *Service) instance(ctx context.Context, id string) (store.Instance, error) {
	inst, err := s.store.Instance(ctx, id)
	fresh := err == nil && !inst.RefreshedAt.IsZero() && s.now().Sub(inst.RefreshedAt) < s.cfg.RefreshAfter
	if fresh {
		return inst, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.Instance{}, s.storeErr("instance", err)
	}
	ci, cerr := s.creator.Instance(ctx, id)
	if cerr != nil {
		if err == nil {
			// Creator is not answering; the last word stands a while longer.
			s.log.Warn("creator not answering; using the last known instance", "instance", id, "err", cerr)
			return inst, nil
		}
		return store.Instance{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonUnknownBot, Message: "creator does not know this bot: " + cerr.Error()}
	}
	inst = store.Instance{Instance: id, Owner: ci.User, Free: ci.Free, PlatformSlots: ci.PlatformSlots, Offered: inst.Offered, RefreshedAt: s.now(), Category: inst.Category}
	if err := s.store.UpsertInstance(ctx, inst); err != nil {
		return store.Instance{}, s.storeErr("instance", err)
	}
	return s.store.Instance(ctx, id)
}

// linkedSeats deals the campaigns into a bot's seats, each with the link
// this bot is to show: the campaign's one shared link once it is active
// (the same URL for every bot, shown only after a click intent), and
// during the move the legacy link, or a per-bot link already made, until
// then. Nothing here talks to Telegram and no new per-bot link is queued:
// MakeLinks makes the shared one ahead of time.
func (s *Service) linkedSeats(ctx context.Context, instance string, owned, offered int, campaigns []store.Campaign) ([]slots.Seat, error) {
	shared, err := s.store.SharedLinks(ctx)
	if err != nil {
		return nil, s.storeErr("shared links", err)
	}
	links, err := s.store.LinksFor(ctx, instance)
	if err != nil {
		return nil, s.storeErr("links", err)
	}
	var linked []slots.Campaign
	for _, c := range campaigns {
		if c.Kind == store.KindView || !c.Placeable() {
			continue
		}
		sc := slots.Campaign{ID: c.ID, ChatID: c.ChatID, Title: c.Title, Main: c.Main, Active: true}
		switch l := shared[c.ID]; {
		case l.State == store.LinkActive && l.ChatID == c.ChatID && l.URL != "":
			sc.JoinURL, sc.SharedLink = l.URL, true
		case c.LegacyURL != "":
			sc.JoinURL = c.LegacyURL
		default:
			if old := links[c.ID]; old.URL != "" && old.ChatID == c.ChatID {
				sc.JoinURL = old.URL
			}
		}
		if sc.JoinURL != "" {
			linked = append(linked, sc)
		}
	}
	return slots.Assign(instance, owned, offered, linked), nil
}

// Membership applies one product's check result. It ends and resumes the stays
// already counted. It counts a new member only while the bot could still be
// showing a campaign's legacy link: with a link of its own, only the
// member-bot's report of a join through it counts.
func (s *Service) Membership(ctx context.Context, e sponsorv1.MembershipEvent) error {
	if err := e.Validate(); err != nil {
		return err
	}
	// While no member-bot can see the chat, nothing is recorded.
	if gap, err := s.store.InGap(ctx, e.ChatID, e.At); err != nil || gap {
		return err
	}
	if !e.Member {
		// Remembered for the re-check after a gap: shown, and not a member.
		kind, err := s.store.PlacementKind(ctx, e.Instance, e.ChatID)
		if err != nil {
			return err
		}
		if kind != "" {
			if err := s.store.Seen(ctx, e.Instance, e.ChatID, e.UserID, kind, e.At); err != nil {
				return err
			}
		}
	} else {
		kind, legacy, err := s.legacyPlacement(ctx, e)
		if err != nil {
			return err
		}
		if legacy {
			return s.store.Credit(ctx, e.Instance, e.ChatID, e.UserID, kind, e.At)
		}
	}
	return s.store.Observe(ctx, e.Instance, e.ChatID, e.UserID, e.Member, e.At)
}

// legacyPlacement reports whether this bot holds the chat in a seat and may
// have shown a legacy link there when the check was made: before the
// campaign's shared link went active, or within a cached reply's life
// after it. Once the shared link is the one shown, a product's check alone
// counts nobody — only an approved join request with a consumed intent.
func (s *Service) legacyPlacement(ctx context.Context, e sponsorv1.MembershipEvent) (string, bool, error) {
	kind, err := s.store.PlacementKind(ctx, e.Instance, e.ChatID)
	if err != nil || kind == "" {
		return "", false, err
	}
	campaigns, err := s.store.CampaignsByChat(ctx, e.ChatID)
	if err != nil {
		return "", false, err
	}
	shared, err := s.store.SharedLinks(ctx)
	if err != nil {
		return "", false, err
	}
	for _, c := range campaigns {
		if c.Kind != store.KindJoin || c.LegacyURL == "" {
			continue
		}
		active := shared[c.ID].ActiveAt
		if active.IsZero() || e.At.Before(active.Add(s.cfg.SlotsTTL+legacyLag)) {
			return kind, true, nil
		}
	}
	return kind, false, nil
}

// ── settlement ─────────────────────────────────────────────────────────────

// Settle runs one pass: re-check open stays, pay what is newly owed per
// bot for today, and finish any payout a crash left pending. It returns
// what it paid. Safe to run any number of times a day: the second run of
// a day finds nothing new (one settlement per bot per day; a bot that
// already settled today waits for tomorrow).
func (s *Service) Settle(ctx context.Context) (adsv1.SettleReply, error) {
	var reply adsv1.SettleReply
	if err := s.finishPending(ctx, &reply); err != nil {
		return reply, err
	}
	s.recheck(ctx)

	st, err := s.store.Settings(ctx)
	if err != nil {
		return reply, err
	}
	policy := st.Policy()
	now := s.now()
	dues, err := s.store.Dues(ctx, now)
	if err != nil {
		return reply, err
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	byBot := map[string]*payBatch{}
	var order []string
	// An advertiser's budget is a hard ceiling across every bot (see ceilings):
	// what is left is handed out in order and a unit worth more than the
	// budget can cover is paid the rest when the campaign is funded again
	// (paid_minor remembers). A paused campaign pays nothing new.
	ceil := &ceilings{s: s, remaining: map[int64]int64{}}
	add := func(inst, owner string, free bool, c store.Campaign, owed int64, member *store.Paid) {
		owed = ceil.clamp(ctx, c, owed)
		if owed == 0 {
			return
		}
		b := byBot[inst]
		if b == nil {
			b = &payBatch{owner: owner, free: free, spends: map[int64]int64{}}
			byBot[inst] = b
			order = append(order, inst)
		}
		b.gross += owed
		b.members++
		if member != nil {
			member.Minor = owed
			b.paid = append(b.paid, *member)
		} else {
			b.viewPaid = append(b.viewPaid, store.ViewPaid{Campaign: c.ID, Minor: owed})
		}
		b.spends[c.ID] += owed
	}
	for _, d := range dues {
		if d.Campaign.State == store.CampaignPaused {
			continue
		}
		earned := settle.Earned(d.Price100, d.RateBps, policy.Share(d.Stayed))
		if owed := settle.Owed(earned, d.PaidMinor); owed > 0 {
			add(d.Instance, d.Owner, d.Free, d.Campaign, owed, &store.Paid{ChatID: d.ChatID, UserID: d.UserID})
		}
	}
	if err := s.addViewDues(ctx, add); err != nil {
		return reply, err
	}
	if err := s.addPublisherDues(ctx, policy, ceil, byBot, &order); err != nil {
		return reply, err
	}
	for _, inst := range order {
		b := byBot[inst]
		// The advertiser is charged the gross. A free bot's renter is paid
		// the free share of it, then the fee comes off; everything the
		// renter does not get is the platform's (the settlement's "fee").
		net, err := s.netPayout(ctx, inst, b, st, policy)
		if err != nil {
			return reply, err
		}
		fee := b.gross - net
		spends := make([]store.Spend, 0, len(b.spends))
		for id, m := range b.spends {
			spends = append(spends, store.Spend{Campaign: id, Minor: m})
		}
		// Trust (AD-07): score the bot's month before paying its day. A
		// score under the operator's line opens the settlement held —
		// recorded, the stays marked paid, nothing transferred.
		score, reasons, hold, err := s.verdict(ctx, inst, b, st, now)
		if err != nil {
			return reply, err
		}
		state := store.SettlementPending
		if hold {
			state = store.SettlementHeld
		}
		opened, err := s.store.OpenSettlement(ctx, store.Settlement{
			Day: day, Instance: inst, Owner: b.owner, Members: b.members, GrossMinor: b.gross, FeeMinor: fee, Asset: st.Asset,
			State: state, Score: score, Reasons: reasons,
		}, b.paid, spends, b.viewPaid...)
		if errors.Is(err, store.ErrConflict) {
			continue // settled today already; tomorrow
		}
		if errors.Is(err, store.ErrBudgetExhausted) {
			// A budget ran out (or its campaign was paused or refunded) between
			// reading the dues and writing the settlement. Nothing was
			// reserved: the settlement and the members' paid amounts rolled
			// back together, so the next pass computes it again from scratch.
			s.log.Warn("budget exhausted; settlement not opened", "instance", inst, "err", err)
			continue
		}
		if err != nil {
			return reply, err
		}
		s.auditSettlement(ctx, opened, b)
		if state == store.SettlementHeld {
			s.log.Warn("settlement held for review", "settlement", opened.ID, "instance", inst, "score", score, "reasons", reasons)
			reply.Held++
			continue
		}
		if err := s.pay(ctx, opened); err != nil {
			s.log.Error("settlement not paid; left pending", "settlement", opened.ID, "err", err)
			continue
		}
		reply.Settlements++
		reply.PaidMinor += opened.NetMinor()
		reply.FeeMinor += opened.FeeMinor
	}
	return reply, nil
}

// platformRoom is how much the platform's own campaigns may pay out now: the
// ads account's balance in the settlement asset, less what advertisers and
// unfinished settlements have a claim on. A wallet that cannot be asked, or
// answers with less than is owed to others, leaves no room — the platform's
// payouts wait, the advertisers' are never touched.
func (s *Service) platformRoom(ctx context.Context) int64 {
	reserved, err := s.store.Reserved(ctx)
	if err != nil {
		s.log.Error("ads reserve unknown; platform payouts wait", "err", err)
		return 0
	}
	bal, err := s.wallet.Balance(ctx, s.cfg.AdsAccount)
	if err != nil {
		s.log.Error("ads balance unknown; platform payouts wait", "err", err)
		return 0
	}
	// Spendable is the account's holdings across the spend order, in the
	// unit of account: what a payout could actually draw on.
	if room := bal.Spendable.Minor() - reserved; room > 0 {
		return room
	}
	return 0
}

// pay moves the money for one settlement and marks it paid. Both
// transfers are keyed by the settlement, so a retry replays.
func (s *Service) pay(ctx context.Context, st store.Settlement) error {
	if net := st.NetMinor(); net > 0 {
		amt, err := moneyv1.NewPositive(moneyv1.Asset(st.Asset), net)
		if err != nil {
			return err
		}
		if err := s.wallet.Transfer(ctx, st.Key(), s.cfg.AdsAccount, st.Owner, amt, "ads_payout"); err != nil {
			return err
		}
	}
	if st.FeeMinor > 0 {
		amt, err := moneyv1.NewPositive(moneyv1.Asset(st.Asset), st.FeeMinor)
		if err != nil {
			return err
		}
		if err := s.wallet.Transfer(ctx, st.FeeKey(), s.cfg.AdsAccount, s.cfg.Revenue, amt, "ads_fee"); err != nil {
			return err
		}
	}
	if err := s.store.MarkPaid(ctx, st.ID, s.now()); err != nil {
		return err
	}
	s.auditPayout(ctx, st)
	return nil
}

// score rates a bot from its last month of memberships and remembers the
// result on the instance, so the hub can show it.
func (s *Service) score(ctx context.Context, instance string, now time.Time) (int, []string, error) {
	stats, err := s.store.TrustStats(ctx, instance, now.Add(-trust.WindowSeconds*time.Second), now,
		trust.ShortStaySeconds, trust.BurstBucketSeconds, trust.FarmThreshold)
	if err != nil {
		return 0, nil, err
	}
	score, reasons := trust.Score(trust.Stats(stats))
	if err := s.store.SetTrust(ctx, instance, score, reasons, now); err != nil {
		return 0, nil, err
	}
	return score, reasons, nil
}

func (s *Service) finishPending(ctx context.Context, reply *adsv1.SettleReply) error {
	pending, err := s.store.Pending(ctx)
	if err != nil {
		return err
	}
	for _, st := range pending {
		if err := s.pay(ctx, st); err != nil {
			s.log.Error("pending settlement still not paid", "settlement", st.ID, "err", err)
			continue
		}
		reply.Settlements++
		reply.PaidMinor += st.NetMinor()
		reply.FeeMinor += st.FeeMinor
	}
	return nil
}

// recheck asks the member-bot about members not seen inside for a while,
// so a stay that ended is not paid as if it went on. Best effort.
func (s *Service) recheck(ctx context.Context) {
	if s.member == nil {
		return
	}
	open, err := s.store.Open(ctx, s.now().Add(-s.cfg.RecheckAfter), 500)
	if err != nil {
		s.log.Warn("open memberships", "err", err)
		return
	}
	for _, m := range open {
		in, err := s.member.IsMember(ctx, m.ChatID, m.UserID)
		if err != nil {
			continue
		}
		if err := s.store.Observe(ctx, m.Instance, m.ChatID, m.UserID, in, s.now()); err != nil {
			s.log.Warn("recheck not recorded", "err", err)
		}
	}
}
