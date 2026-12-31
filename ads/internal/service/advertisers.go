package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// The advertiser's side: anyone with a channel and a wallet proposes a
// campaign, an operator approves it, the advertiser funds it, and the
// budget is spent on renters until it runs out. This is what the old
// ads-bot's "lock rental" was, minus the 24-hour escrow: a stay is paid as
// it lengthens, so there is nothing to claw back.

// Reasons callers can act on.
const (
	ReasonInsufficientFunds = "insufficient_funds"
	ReasonNotPending        = "not_pending"
	ReasonWrongState        = "wrong_state"
)

// MyCampaigns answers svc.v1.ads.campaigns.mine.
func (s *Service) MyCampaigns(ctx context.Context, req adsv1.ForUser) (adsv1.CampaignList, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.CampaignList{}, err
	}
	if !strings.HasPrefix(req.User, "user:") {
		return adsv1.CampaignList{}, fault(CodeInvalidArgument, "user must be \"user:<telegram id>\"")
	}
	list, err := s.store.CampaignsFor(ctx, req.User)
	if err != nil {
		return adsv1.CampaignList{}, s.storeErr("campaigns", err)
	}
	out := adsv1.CampaignList{Items: make([]adsv1.Campaign, 0, len(list))}
	for _, c := range list {
		out.Items = append(out.Items, s.view(ctx, c))
	}
	return out, nil
}

// CreateCampaign answers svc.v1.ads.campaign.create: a proposal, pending
// until an operator looks at the channel. The same key again returns the
// campaign it made the first time.
func (s *Service) CreateCampaign(ctx context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Campaign{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "%v", err)
	}
	if c, err := s.store.CampaignByKey(ctx, req.User, req.Key); err == nil {
		if c.Kind == store.KindJoin && strings.TrimSpace(req.JoinURL) != "" {
			if _, ok, lerr := s.store.SharedLinkOf(ctx, c.ID); lerr == nil && !ok {
				if err := s.registerLink(ctx, c, strings.TrimSpace(req.JoinURL)); err != nil {
					return adsv1.Campaign{}, err
				}
			}
		}
		return s.view(ctx, c), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return adsv1.Campaign{}, s.storeErr("campaign", err)
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("settings", err)
	}
	if req.PricePer100.Asset != st.Asset || req.PricePer100.Asset != adsv1.AssetTON {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "prices are in %s", adsv1.AssetTON)
	}
	proposal := store.Campaign{
		Kind: store.KindJoin, ChatID: req.ChatID, Title: strings.TrimSpace(req.Title),
		Price100: req.PricePer100.Minor, PriceAsset: req.PricePer100.Asset, Advertiser: req.User,
		Publishers: req.Publishers, PostHours: req.PostHours,
	}
	if req.Kind == adsv1.KindView {
		raw, err := s.prepareCreative(ctx, req)
		if err != nil {
			return adsv1.Campaign{}, err
		}
		proposal.Kind, proposal.ChatID, proposal.Creative = store.KindView, 0, raw
	}
	c, err := s.store.Propose(ctx, proposal, req.Key)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return adsv1.Campaign{}, fault(CodeConflict, "this channel is already a campaign")
		}
		return adsv1.Campaign{}, s.storeErr("propose", err)
	}
	if c.Kind == store.KindJoin {
		// The advertiser's own shared link, awaiting its proving join
		// request; empty means the system makes the campaign's one link.
		if err := s.registerLink(ctx, c, strings.TrimSpace(req.JoinURL)); err != nil {
			return adsv1.Campaign{}, err
		}
		c, _ = s.refreshReadiness(ctx, c, true)
		s.sweepAdvertiserChats(ctx)
	}
	return s.view(ctx, c), nil
}

// FundCampaign answers svc.v1.ads.campaign.fund: money moves from the
// advertiser's wallet into the ads account (escrow), then the budget grows.
// Both steps are keyed, so a retry after a lost answer does neither twice:
// the wallet replays the transfer and the store refuses the second fund row
// — which is read here as "already done".
func (s *Service) FundCampaign(ctx context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Campaign{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.mine(ctx, req.ID, req.User)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	switch c.State {
	case store.CampaignRejected, store.CampaignDeleted:
		return adsv1.Campaign{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonWrongState, Message: "a " + c.State + " campaign cannot be funded"}
	}
	if req.Amount.Asset != c.PriceAsset {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "the budget is in %s", c.PriceAsset)
	}
	amt, err := moneyv1.NewPositive(moneyv1.Asset(req.Amount.Asset), req.Amount.Minor)
	if err != nil {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "%v", err)
	}
	key := fmt.Sprintf("fund:%d:%s", c.ID, req.Key)
	if err := s.wallet.Transfer(ctx, key, req.User, s.cfg.AdsAccount, amt, "ads_budget"); err != nil {
		if errorsv1.Reason(err) == walletv1.ReasonInsufficientFunds {
			return adsv1.Campaign{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonInsufficientFunds, Message: "your balance does not cover this amount"}
		}
		s.log.Error("funding transfer failed", "campaign", c.ID, "err", err)
		return adsv1.Campaign{}, fault(CodeFailedPrecondition, "the wallet did not accept the transfer; nothing was charged")
	}
	funded, err := s.store.Fund(ctx, c.ID, req.User, key, req.Amount.Minor)
	if errors.Is(err, store.ErrConflict) {
		funded, err = s.store.Campaign(ctx, c.ID)
	}
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("fund", err)
	}
	return campaignView(funded), nil
}

// PauseCampaign answers svc.v1.ads.campaign.pause: active ↔ paused.
func (s *Service) PauseCampaign(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error) {
	c, err := s.actionable(ctx, req)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	var next string
	switch c.State {
	case store.CampaignActive:
		next = store.CampaignPaused
	case store.CampaignPaused:
		next = store.CampaignActive
		if !c.Platform() && c.Remaining() == 0 {
			next = store.CampaignExhausted
		}
	default:
		return adsv1.Campaign{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonWrongState, Message: "a " + c.State + " campaign cannot be paused or resumed"}
	}
	out, err := s.store.SetState(ctx, c.ID, next, "", "", 0, s.now())
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("pause", err)
	}
	return s.view(ctx, out), nil
}

// DeleteCampaign answers svc.v1.ads.campaign.delete: the campaign ends and
// whatever budget is left goes back to the advertiser, keyed on the amount
// so a retry refunds once.
func (s *Service) DeleteCampaign(ctx context.Context, req adsv1.CampaignAction) (adsv1.Campaign, error) {
	c, err := s.actionable(ctx, req)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	// Stop spending first. A settlement only draws on an active campaign
	// (store.OpenSettlement), so once this is written the unspent budget can
	// no longer shrink and the refund below is exactly what is left. A retry
	// after a crash finds the campaign deleted with money still in it and
	// finishes the refund (keyed, so it is sent once).
	if c.State != store.CampaignDeleted {
		if c, err = s.store.SetState(ctx, c.ID, store.CampaignDeleted, "", "", 0, s.now()); err != nil {
			return adsv1.Campaign{}, s.storeErr("delete", err)
		}
	}
	refund, err := s.refund(ctx, c)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	if refund == 0 {
		return s.view(ctx, c), nil
	}
	out, err := s.store.SetState(ctx, c.ID, store.CampaignDeleted, "", "", refund, s.now())
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("delete", err)
	}
	return s.view(ctx, out), nil
}

// DecideCampaign answers svc.v1.ads.campaign.decide: an operator approves
// (active) or rejects (refunding whatever was put in) a pending campaign.
func (s *Service) DecideCampaign(ctx context.Context, req adsv1.DecideCampaign) (adsv1.Campaign, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Campaign{}, err
	}
	if req.ID <= 0 || req.By == "" {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "id and by are required")
	}
	c, err := s.store.Campaign(ctx, req.ID)
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("campaign", err)
	}
	if c.State != store.CampaignPending {
		return adsv1.Campaign{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonNotPending, Message: "campaign is " + c.State}
	}
	if req.Approve {
		// Looked at once more now, so the advertiser hears one answer.
		c, _ = s.refreshReadiness(ctx, c, true)
	}
	next, refund := store.CampaignActive, int64(0)
	if !req.Approve {
		next = store.CampaignRejected
		if refund, err = s.refund(ctx, c); err != nil {
			return adsv1.Campaign{}, err
		}
	} else if c.Remaining() == 0 {
		next = store.CampaignExhausted // approved, but nothing to spend yet
	}
	out, err := s.store.SetState(ctx, c.ID, next, req.By, strings.TrimSpace(req.Note), refund, s.now())
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("decide", err)
	}
	view := s.view(ctx, out)
	if s.onDecision != nil {
		s.onDecision(ctx, view)
	}
	return view, nil
}

// refund returns the unspent budget to the advertiser, keyed on the
// campaign and the budget total so far, and reports how much went back.
func (s *Service) refund(ctx context.Context, c store.Campaign) (int64, error) {
	left := c.Remaining()
	if c.Platform() || left <= 0 {
		return 0, nil
	}
	amt, err := moneyv1.NewPositive(moneyv1.Asset(c.PriceAsset), left)
	if err != nil {
		return 0, fault(CodeInternal, "refund amount: %v", err)
	}
	key := fmt.Sprintf("refund:%d:%d", c.ID, c.BudgetMinor)
	if err := s.wallet.Transfer(ctx, key, s.cfg.AdsAccount, c.Advertiser, amt, "ads_refund"); err != nil {
		s.log.Error("refund failed", "campaign", c.ID, "err", err)
		return 0, fault(CodeFailedPrecondition, "the wallet did not accept the refund; nothing changed")
	}
	return left, nil
}

// mine reads a campaign the user owns; "not yours" is "not found".
func (s *Service) mine(ctx context.Context, id int64, user string) (store.Campaign, error) {
	c, err := s.store.Campaign(ctx, id)
	if err != nil {
		return store.Campaign{}, s.storeErr("campaign", err)
	}
	if user != "" && c.Advertiser != user {
		return store.Campaign{}, fault(CodeNotFound, "campaign: not found")
	}
	return c, nil
}

// actionable checks a pause/delete: the advertiser on their own campaign,
// or an operator on any advertiser's.
func (s *Service) actionable(ctx context.Context, req adsv1.CampaignAction) (store.Campaign, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return store.Campaign{}, err
	}
	if req.ID <= 0 {
		return store.Campaign{}, fault(CodeInvalidArgument, "id is required")
	}
	if req.User == "" {
		if err := s.operator(ctx, req.Caller); err != nil {
			return store.Campaign{}, err
		}
	}
	c, err := s.mine(ctx, req.ID, req.User)
	if err != nil {
		return store.Campaign{}, err
	}
	if c.Platform() {
		return store.Campaign{}, fault(CodeFailedPrecondition, "the platform's own campaigns are edited, not paused or deleted")
	}
	return c, nil
}
