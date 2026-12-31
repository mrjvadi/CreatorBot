package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/settle"
	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// The management surface: svc.v1.ads.*. Operator subjects need an operator
// caller (the hub); the two console subjects need any trusted service and
// scope by the user it names.

func (s *Service) service(ctx context.Context, c adsv1.Caller) error {
	if err := c.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	if !s.auth.Service(ctx, c.ServiceID) {
		return fault(CodeUnauthenticated, "caller %q is not authorized", c.ServiceID)
	}
	return nil
}

func (s *Service) operator(ctx context.Context, c adsv1.Caller) error {
	if err := s.service(ctx, c); err != nil {
		return err
	}
	if !s.auth.Operator(ctx, c.ServiceID) {
		return fault(CodePermissionDenied, "caller %q is not an operator", c.ServiceID)
	}
	return nil
}

func money(asset string, minor int64) adsv1.Money { return adsv1.Money{Asset: asset, Minor: minor} }

// ── categories ─────────────────────────────────────────────────────────────

func categoryView(c store.Category) adsv1.Category {
	return adsv1.Category{ID: c.ID, Title: c.Title, Description: c.Description, RateBps: c.RateBps, Archived: c.Archived, Instances: c.Instances}
}

// Categories answers svc.v1.ads.categories.
func (s *Service) Categories(ctx context.Context, req adsv1.AdminRequest) (adsv1.CategoryList, error) {
	if err := s.service(ctx, req.Caller); err != nil { // renters pick from it too
		return adsv1.CategoryList{}, err
	}
	list, err := s.store.Categories(ctx)
	if err != nil {
		return adsv1.CategoryList{}, s.storeErr("categories", err)
	}
	out := adsv1.CategoryList{Items: make([]adsv1.Category, 0, len(list))}
	for _, c := range list {
		out.Items = append(out.Items, categoryView(c))
	}
	return out, nil
}

// SaveCategory answers svc.v1.ads.category.save.
func (s *Service) SaveCategory(ctx context.Context, req adsv1.SaveCategory) (adsv1.Category, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Category{}, err
	}
	c := req.Category
	c.ID, c.Title = strings.TrimSpace(c.ID), strings.TrimSpace(c.Title)
	if err := c.Validate(); err != nil {
		return adsv1.Category{}, fault(CodeInvalidArgument, "%v", err)
	}
	if err := s.store.SaveCategory(ctx, store.Category{ID: c.ID, Title: c.Title, Description: c.Description, RateBps: c.RateBps, Archived: c.Archived}); err != nil {
		return adsv1.Category{}, s.storeErr("save category", err)
	}
	saved, err := s.store.Category(ctx, c.ID)
	if err != nil {
		return adsv1.Category{}, s.storeErr("category", err)
	}
	return categoryView(saved), nil
}

// ── campaigns ──────────────────────────────────────────────────────────────

func campaignView(c store.Campaign) adsv1.Campaign {
	return adsv1.Campaign{ID: c.ID, ChatID: c.ChatID, Title: c.Title,
		Kind: c.Kind, PricePer100: money(c.PriceAsset, c.Price100), Creative: creativeView(c), Views: c.Views, Main: c.Main,
		Advertiser: c.Advertiser, State: c.State,
		Budget: money(c.PriceAsset, c.BudgetMinor), Spent: money(c.PriceAsset, c.SpentMinor), Refunded: money(c.PriceAsset, c.RefundedMinor),
		Note: c.Note, Readiness: c.Readiness, Members: c.Members, Joined: c.Joined, CreatedAt: c.CreatedAt,
		Publishers: c.Publishers, PostHours: c.PostHours, LinkState: linkStateOf(c)}
}

func creativeView(c store.Campaign) *adsv1.Creative {
	if c.Kind != store.KindView {
		return nil
	}
	cr, err := creativeOf(c)
	if err != nil {
		return nil
	}
	return &cr
}

// Campaigns answers svc.v1.ads.campaigns.
func (s *Service) Campaigns(ctx context.Context, req adsv1.AdminRequest) (adsv1.CampaignList, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.CampaignList{}, err
	}
	list, err := s.store.Campaigns(ctx)
	if err != nil {
		return adsv1.CampaignList{}, s.storeErr("campaigns", err)
	}
	out := adsv1.CampaignList{Items: make([]adsv1.Campaign, 0, len(list))}
	for _, c := range list {
		out.Items = append(out.Items, s.view(ctx, c))
	}
	return out, nil
}

// SaveCampaign answers svc.v1.ads.campaign.save. The price must be in the
// platform's asset: one unit of account, so payouts add up.
func (s *Service) SaveCampaign(ctx context.Context, req adsv1.SaveCampaign) (adsv1.Campaign, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Campaign{}, err
	}
	c := req.Campaign
	c.Title = strings.TrimSpace(c.Title)
	var cur store.Campaign
	if c.ID != 0 {
		var err error
		if cur, err = s.store.Campaign(ctx, c.ID); err != nil {
			return adsv1.Campaign{}, s.storeErr("campaign", err)
		}
	}
	if err := c.Validate(); err != nil {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "%v", err)
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("settings", err)
	}
	if c.PricePer100.Asset != st.Asset || c.PricePer100.Asset != adsv1.AssetTON {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "campaign prices are in %s", adsv1.AssetTON)
	}
	if c.Kind == adsv1.KindView {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "view campaigns are proposed by advertisers; an operator approves them")
	}
	state := c.State
	switch state {
	case "", store.CampaignActive:
		state = store.CampaignActive
	case store.CampaignPaused:
	default:
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "an operator sets a campaign active or paused; %q is decided elsewhere", state)
	}
	if c.ID != 0 && !cur.Platform() {
		return adsv1.Campaign{}, fault(CodeFailedPrecondition, "campaign %d belongs to an advertiser; decide, pause or delete it instead", c.ID)
	}
	saved, err := s.store.SaveCampaign(ctx, store.Campaign{ID: c.ID, ChatID: c.ChatID, Title: c.Title,
		Price100: c.PricePer100.Minor, PriceAsset: c.PricePer100.Asset, Main: c.Main, State: state,
		Publishers: c.Publishers, PostHours: c.PostHours})
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("save campaign", err)
	}
	saved, _ = s.refreshReadiness(ctx, saved, true)
	s.sweepAdvertiserChats(ctx)
	return s.view(ctx, saved), nil
}

// linkStateOf is the fallback before a campaign has a shared-link row at
// all: why no bot can show it yet though it is ready. view() replaces it
// with the shared link's own state whenever there is one.
func linkStateOf(c store.Campaign) string {
	switch {
	case c.Kind == store.KindView || !c.Covered() || c.LegacyURL != "" || c.LinksMade > 0:
		return ""
	case c.LinksFailed > 0:
		return adsv1.LinkStateFailed
	default:
		// Covered, no legacy link, no shared link yet: it is being made.
		return adsv1.LinkStatePending
	}
}

// ── settings ───────────────────────────────────────────────────────────────

func settingsView(st store.Settings) adsv1.Settings {
	out := adsv1.Settings{FeeBps: st.FeeBps, FreeShareBps: st.FreeShareBps, HoldBelow: st.HoldBelow, Asset: st.Asset, PublisherDailyCap: st.PublisherDailyCap, GroupMinScore: st.GroupMinScore, PlatformButtons: st.PlatformButtons, Tiers: make([]adsv1.Tier, 0, len(st.Tiers))}
	for _, t := range st.Tiers {
		out.Tiers = append(out.Tiers, adsv1.Tier{MinStaySeconds: t.MinStaySeconds, ShareBps: t.ShareBps})
	}
	return out
}

// Settings answers svc.v1.ads.settings.
func (s *Service) Settings(ctx context.Context, req adsv1.AdminRequest) (adsv1.Settings, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Settings{}, err
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.Settings{}, s.storeErr("settings", err)
	}
	return s.countedSettings(ctx, st)
}

// SaveSettings answers svc.v1.ads.settings.save.
func (s *Service) SaveSettings(ctx context.Context, req adsv1.SaveSettings) (adsv1.Settings, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Settings{}, err
	}
	if err := req.Settings.Validate(); err != nil {
		return adsv1.Settings{}, fault(CodeInvalidArgument, "%v", err)
	}
	st := store.Settings{FeeBps: req.Settings.FeeBps, FreeShareBps: req.Settings.FreeShareBps, HoldBelow: req.Settings.HoldBelow, Asset: req.Settings.Asset,
		PublisherDailyCap: req.Settings.PublisherDailyCap, GroupMinScore: req.Settings.GroupMinScore, PlatformButtons: req.Settings.PlatformButtons}
	for _, t := range req.Settings.Tiers {
		st.Tiers = append(st.Tiers, store.Tier{MinStaySeconds: t.MinStaySeconds, ShareBps: t.ShareBps})
	}
	prev, next, err := s.store.SaveSettings(ctx, st)
	if err != nil {
		return adsv1.Settings{}, s.storeErr("save settings", err)
	}
	st.PlatformButtons = next
	if prev != next {
		operator, _ := strconv.ParseInt(strings.TrimPrefix(req.By, "user:"), 10, 64)
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditPlatformButtons, Actor: req.Caller.ServiceID, User: operator,
			Detail: "platform buttons: " + prev + " -> " + next})
	}
	return s.countedSettings(ctx, st)
}

// countedSettings is the policy with the number of bots the buttons mode reaches.
func (s *Service) countedSettings(ctx context.Context, st store.Settings) (adsv1.Settings, error) {
	out := settingsView(st)
	var err error
	if out.FreeBots, out.PaidBots, err = s.store.BotCounts(ctx); err != nil {
		return adsv1.Settings{}, s.storeErr("count bots", err)
	}
	return out, nil
}

// ── settlements, stats ─────────────────────────────────────────────────────

func settlementView(st store.Settlement) adsv1.Settlement {
	return adsv1.Settlement{ID: st.ID, Day: st.Day.Format("2006-01-02"), Instance: st.Instance, Owner: st.Owner, Members: st.Members,
		Gross: money(st.Asset, st.GrossMinor), Fee: money(st.Asset, st.FeeMinor), Net: money(st.Asset, st.NetMinor()),
		State: st.State, At: st.CreatedAt, Score: st.Score, Reasons: st.Reasons}
}

// ReleaseSettlement answers svc.v1.ads.settlement.release: the operator
// looked and the payout goes through.
func (s *Service) ReleaseSettlement(ctx context.Context, req adsv1.SettlementAction) (adsv1.Settlement, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Settlement{}, err
	}
	if req.ID <= 0 {
		return adsv1.Settlement{}, fault(CodeInvalidArgument, "id is required")
	}
	st, err := s.store.Release(ctx, req.ID)
	if errors.Is(err, store.ErrNotFound) {
		return adsv1.Settlement{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonNotHeld, Message: "only a held settlement can be released"}
	}
	if err != nil {
		return adsv1.Settlement{}, s.storeErr("release", err)
	}
	if err := s.pay(ctx, st); err != nil {
		s.log.Error("released settlement not paid; left pending", "settlement", st.ID, "err", err)
		return settlementView(st), nil // the settle loop finishes it
	}
	st, err = s.store.Settlement(ctx, st.ID)
	if err != nil {
		return adsv1.Settlement{}, s.storeErr("settlement", err)
	}
	return settlementView(st), nil
}

// VoidSettlement answers svc.v1.ads.settlement.void: the traffic was not
// real; nobody is paid and the advertisers get their spend back.
func (s *Service) VoidSettlement(ctx context.Context, req adsv1.SettlementAction) (adsv1.Settlement, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Settlement{}, err
	}
	if req.ID <= 0 {
		return adsv1.Settlement{}, fault(CodeInvalidArgument, "id is required")
	}
	st, err := s.store.Void(ctx, req.ID)
	if errors.Is(err, store.ErrNotFound) {
		return adsv1.Settlement{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonNotHeld, Message: "only a held settlement can be voided"}
	}
	if err != nil {
		return adsv1.Settlement{}, s.storeErr("void", err)
	}
	minor := st.NetMinor()
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditVoid, Actor: req.Caller.ServiceID, Source: st.Instance, Minor: &minor, Asset: st.Asset, WalletKey: st.Key(),
		Detail: fmt.Sprintf("held settlement %d voided by the operator", st.ID)})
	return settlementView(st), nil
}

// Settlements answers svc.v1.ads.settlements: all for an operator; one
// bot's for its owner.
func (s *Service) Settlements(ctx context.Context, req adsv1.SettlementsRequest) (adsv1.SettlementList, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.SettlementList{}, err
	}
	if req.User != "" || req.Instance == "" {
		if req.Instance == "" {
			if err := s.operator(ctx, req.Caller); err != nil {
				return adsv1.SettlementList{}, err
			}
		} else if _, err := s.owned(ctx, req.Instance, req.User); err != nil {
			return adsv1.SettlementList{}, err
		}
	} else if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.SettlementList{}, err
	}
	list, err := s.store.Settlements(ctx, req.Instance, req.Limit)
	if err != nil {
		return adsv1.SettlementList{}, s.storeErr("settlements", err)
	}
	out := adsv1.SettlementList{Items: make([]adsv1.Settlement, 0, len(list))}
	for _, st := range list {
		out.Items = append(out.Items, settlementView(st))
	}
	return out, nil
}

// Stats answers svc.v1.ads.stats.
func (s *Service) Stats(ctx context.Context, req adsv1.AdminRequest) (adsv1.Stats, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Stats{}, err
	}
	st, err := s.store.Stats(ctx)
	if err != nil {
		return adsv1.Stats{}, s.storeErr("stats", err)
	}
	set, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.Stats{}, s.storeErr("settings", err)
	}
	pending, err := s.accrued(ctx, "")
	if err != nil {
		return adsv1.Stats{}, err
	}
	return adsv1.Stats{Campaigns: st.Campaigns, Categories: st.Categories, Bots: st.Bots, Inside: st.Inside, JoinedToday: st.JoinedToday,
		PaidTotal: money(set.Asset, st.PaidMinor), FeeTotal: money(set.Asset, st.FeeMinor), PendingPayout: money(set.Asset, pending), Held: st.Held}, nil
}

// SettleNow answers svc.v1.ads.settle: run a pass on demand.
func (s *Service) SettleNow(ctx context.Context, req adsv1.AdminRequest) (adsv1.SettleReply, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.SettleReply{}, err
	}
	reply, err := s.Settle(ctx)
	if err != nil {
		return reply, s.storeErr("settle", err)
	}
	return reply, nil
}

// accrued is what is earned but not yet settled, gross, for one bot or
// all — the console's "since the last payout" figure.
func (s *Service) accrued(ctx context.Context, instance string) (int64, error) {
	st, err := s.store.Settings(ctx)
	if err != nil {
		return 0, s.storeErr("settings", err)
	}
	policy := st.Policy()
	dues, err := s.store.Dues(ctx, s.now())
	if err != nil {
		return 0, s.storeErr("dues", err)
	}
	var sum int64
	for _, d := range dues {
		if instance != "" && d.Instance != instance {
			continue
		}
		earned := settle.Earned(d.Price100, d.RateBps, policy.Share(d.Stayed))
		owed := settle.Owed(earned, d.PaidMinor)
		if d.Free {
			owed = settle.Portion(owed, st.FreeShareBps) // the renter's part of it
		}
		sum += owed
	}
	views, err := s.accruedViews(ctx, instance, st.FreeShareBps)
	return sum + views, err
}

// ── a renter's bot ─────────────────────────────────────────────────────────

// owned reads a bot the ads service knows, refusing to reveal one that user
// does not own. Unknown and not-yours are the same answer.
func (s *Service) owned(ctx context.Context, id, user string) (store.Instance, error) {
	inst, err := s.instance(ctx, id)
	if err != nil {
		var f Fault
		if errors.As(err, &f) && f.Reason == ReasonUnknownBot {
			return store.Instance{}, fault(CodeNotFound, "bot: not found")
		}
		return store.Instance{}, err
	}
	if user != "" && inst.Owner != user {
		return store.Instance{}, fault(CodeNotFound, "bot: not found")
	}
	return inst, nil
}

func (s *Service) instanceView(ctx context.Context, inst store.Instance) (adsv1.Instance, error) {
	cat, err := s.store.Category(ctx, inst.Category)
	if err != nil {
		return adsv1.Instance{}, s.storeErr("category", err)
	}
	st, err := s.store.InstanceStats(ctx, inst.Instance)
	if err != nil {
		return adsv1.Instance{}, s.storeErr("instance stats", err)
	}
	set, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.Instance{}, s.storeErr("settings", err)
	}
	acc, err := s.accrued(ctx, inst.Instance)
	if err != nil {
		return adsv1.Instance{}, err
	}
	views, err := s.store.InstanceViews(ctx, inst.Instance)
	if err != nil {
		return adsv1.Instance{}, s.storeErr("instance views", err)
	}
	share := 10000
	if inst.Free {
		share = set.FreeShareBps
	}
	out := adsv1.Instance{Instance: inst.Instance, Category: cat.ID, RateBps: cat.RateBps, Free: inst.Free, ShareBps: share,
		Joined: st.Joined, Inside: st.Inside, Views: views, EarnedTotal: money(set.Asset, st.NetPaidMinor), Accrued: money(set.Asset, acc)}
	_, blocked, err := s.store.BotQuality(ctx, inst.Instance)
	if err != nil {
		return adsv1.Instance{}, s.storeErr("bot quality", err)
	}
	out.PlatformButtons = set.PlatformButtons
	if !blocked {
		out.PlatformSlots = platformSeats(set.PlatformButtons, inst)
	}
	if !inst.TrustAt.IsZero() {
		out.Trust, out.TrustLabel, out.TrustReasons, out.TrustedAt = inst.TrustScore, trust.Label(inst.TrustScore), inst.TrustReasons, inst.TrustAt
	}
	return out, nil
}

// Instance answers svc.v1.ads.instance.
func (s *Service) Instance(ctx context.Context, req adsv1.InstanceRequest) (adsv1.Instance, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Instance{}, err
	}
	if req.Instance == "" {
		return adsv1.Instance{}, fault(CodeInvalidArgument, "instance is required")
	}
	if req.User == "" {
		if err := s.operator(ctx, req.Caller); err != nil {
			return adsv1.Instance{}, err
		}
	}
	inst, err := s.owned(ctx, req.Instance, req.User)
	if err != nil {
		return adsv1.Instance{}, err
	}
	view, err := s.instanceView(ctx, inst)
	if err != nil {
		return adsv1.Instance{}, err
	}
	if req.User != "" {
		// The score is the operator's tool, not a grade shown to the renter.
		view.Trust, view.TrustLabel, view.TrustReasons, view.TrustedAt = 0, "", nil, time.Time{}
	}
	return view, nil
}

// SetCategory answers svc.v1.ads.instance.category.
func (s *Service) SetCategory(ctx context.Context, req adsv1.SetCategory) (adsv1.Instance, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Instance{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Instance{}, fault(CodeInvalidArgument, "%v", err)
	}
	// The operator alone says what kind of channel a bot serves (AD-03):
	// the rate hangs on it, and a renter would pick the dearest.
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Instance{}, err
	}
	if req.User != "" {
		return adsv1.Instance{}, Fault{Code: CodePermissionDenied, Reason: ReasonOperatorDecides, Message: "the platform admin sets a bot's category"}
	}
	inst, err := s.owned(ctx, req.Instance, "")
	if err != nil {
		return adsv1.Instance{}, err
	}
	cat, err := s.store.Category(ctx, req.Category)
	if err != nil || cat.Archived {
		return adsv1.Instance{}, fault(CodeInvalidArgument, "category %q is not available", req.Category)
	}
	if err := s.store.SetCategory(ctx, inst.Instance, cat.ID); err != nil {
		return adsv1.Instance{}, s.storeErr("set category", err)
	}
	inst.Category = cat.ID
	return s.instanceView(ctx, inst)
}
