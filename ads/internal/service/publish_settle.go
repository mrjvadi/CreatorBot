package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/settle"
	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// Publisher settlement. A publisher's member is worth what the chat's rate
// says (a channel's fixed rate, a group's tier rate, per 1000 joins) times
// the stay share times q, capped at what the campaign charges for the member.
// The campaign is charged the gross the same way a bot's stays are; the
// publisher is paid the net, the platform keeps the rest as the settlement's
// fee. One settlement per source per day, keyed settle:<source>:<day>.

// pubRatioBps is how much of a member's gross the publisher gets, in basis
// points: (rate per 1000) / (price per 100 / 100 members) × q, never over 100%.
func pubRatioBps(rateMinor, price100 int64, q float64) int {
	if rateMinor <= 0 || price100 <= 0 || q <= 0 {
		return 0
	}
	bps := min(rateMinor*1000/price100, 10000)
	return int(float64(bps) * min(q, 1))
}

func (s *Service) addPublisherDues(ctx context.Context, policy settle.Policy, ceil *ceilings, byBot map[string]*payBatch, order *[]string) error {
	now := s.now()
	dues, err := s.store.PublisherDues(ctx, now)
	if err != nil {
		return s.storeErr("publisher dues", err)
	}
	for _, d := range dues {
		if d.Campaign.State == store.CampaignPaused || d.RateMinor <= 0 {
			continue
		}
		share := policy.Share(d.Stayed)
		owed := settle.Owed(settle.Earned(d.Price100, 10000, share), d.PaidMinor)
		if owed = ceil.clamp(ctx, d.Campaign, owed); owed == 0 {
			continue
		}
		b := byBot[d.Instance]
		if b == nil {
			b = &payBatch{owner: ownerParty(d.Owner), pub: true, spends: map[int64]int64{}}
			byBot[d.Instance] = b
			*order = append(*order, d.Instance)
		}
		b.gross += owed
		b.net += settle.Portion(owed, pubRatioBps(d.RateMinor, d.Price100, d.Q))
		b.members++
		b.paid = append(b.paid, store.Paid{ChatID: d.ChatID, UserID: d.UserID, Minor: owed})
		b.spends[d.Campaign.ID] += owed
		b.lines = append(b.lines, auditLine{campaign: d.Campaign.ID, user: d.UserID, chat: d.ChatID, minor: owed, shareBps: share})
	}
	return nil
}

// pendingFor is the net a publisher chat has earned and not been settled for,
// as the next settlement would compute it (before any ceiling).
func (s *Service) pendingFor(ctx context.Context, source string, policy settle.Policy) (int64, error) {
	now := s.now()
	dues, err := s.store.PublisherDues(ctx, now)
	if err != nil {
		return 0, s.storeErr("publisher dues", err)
	}
	var sum int64
	for _, d := range dues {
		if d.Instance != source || d.Campaign.State == store.CampaignPaused || d.RateMinor <= 0 {
			continue
		}
		owed := settle.Owed(settle.Earned(d.Price100, 10000, policy.Share(d.Stayed)), d.PaidMinor)
		sum += settle.Portion(owed, pubRatioBps(d.RateMinor, d.Price100, d.Q))
	}
	return sum, nil
}

// verdict decides whether a batch's settlement is held, and records the score
// it was held on. A bot is scored from its month; a publisher chat carries
// the daily verification's result: suspicious or worse is held.
func (s *Service) verdict(ctx context.Context, source string, b *payBatch, st store.Settings, now time.Time) (int, []string, bool, error) {
	if !b.pub {
		score, reasons, err := s.score(ctx, source, now)
		if err != nil {
			return 0, nil, false, err
		}
		_, blocked, err := s.store.BotQuality(ctx, source)
		if err != nil {
			return 0, nil, false, s.storeErr("bot quality", err)
		}
		// One rule for every source: the daily verification's suspicious-or-worse holds the payout.
		return score, reasons, blocked || trust.Hold(score, st.HoldBelow, reasons), nil
	}
	_, id, _ := store.ParseSource(source)
	c, err := s.store.PublisherChat(ctx, id)
	if err != nil {
		return 0, nil, false, s.storeErr("chat", err)
	}
	var reasons []string
	if h, err := s.store.ScoreHistory(ctx, source, 1); err == nil && len(h) == 1 {
		for _, r := range h[0].Reasons {
			reasons = append(reasons, r.Key)
		}
	}
	return c.Score, reasons, c.State == store.ChatSuspicious, nil
}

// auditSettlement writes the lines of a freshly opened settlement.
func (s *Service) auditSettlement(ctx context.Context, st store.Settlement, b *payBatch) {
	for _, l := range b.lines {
		minor := l.minor
		_, chatID, _ := store.ParseSource(st.Instance)
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditTier, Campaign: l.campaign, Chat: chatID, User: l.user, Source: st.Instance, Minor: &minor, Asset: st.Asset,
			Detail: fmt.Sprintf("stay share %d bps; settlement %d", l.shareBps, st.ID)})
	}
	if st.State == store.SettlementHeld {
		minor := st.NetMinor()
		_, chatID, _ := store.ParseSource(st.Instance)
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditHold, Chat: chatID, Source: st.Instance, Minor: &minor, Asset: st.Asset, WalletKey: st.Key(),
			Detail: fmt.Sprintf("settlement %d held at score %d %v", st.ID, st.Score, st.Reasons)})
	}
}

// auditPayout writes the payout line with its wallet key.
func (s *Service) auditPayout(ctx context.Context, st store.Settlement) {
	minor := st.NetMinor()
	row := store.AuditRow{Kind: adsv1.AuditPayout, Source: st.Instance, Minor: &minor, Asset: st.Asset, WalletKey: st.Key(), At: s.now(),
		Detail: fmt.Sprintf("settlement %d to %s, %d members", st.ID, st.Owner, st.Members)}
	if _, id, ok := store.ParseSource(st.Instance); ok {
		row.Chat = id
	}
	if n, err := strconv.ParseInt(strings.TrimPrefix(st.Owner, "user:"), 10, 64); err == nil {
		row.User = n
	}
	s.audit(ctx, row)
}

// applyQuality multiplies a bot's renter share by its quality q (a publisher's
// q is already inside its net). A bot never scored has q 1: nothing changes.
func (s *Service) applyQuality(ctx context.Context, inst string, b *payBatch, renter int64) (int64, error) {
	if b.pub {
		return renter, nil
	}
	q, _, err := s.store.BotQuality(ctx, inst)
	if err != nil {
		return 0, s.storeErr("bot quality", err)
	}
	if q >= 1 {
		return renter, nil
	}
	return settle.Portion(renter, int(q*10000)), nil
}

// netPayout is what a batch's owner is paid: for a bot, the advertiser's gross
// (less the free-plan share) × q, then the platform's fee off; for a publisher,
// the net its stays earned at the chat's rate.
func (s *Service) netPayout(ctx context.Context, inst string, b *payBatch, st store.Settings, policy settle.Policy) (int64, error) {
	if b.pub {
		return b.net, nil
	}
	renter := b.gross
	if b.free {
		renter = settle.Portion(b.gross, st.FreeShareBps)
	}
	renter, err := s.applyQuality(ctx, inst, b, renter)
	if err != nil {
		return 0, err
	}
	_, net := settle.Split(renter, policy.Fee)
	return net, nil
}

// seatBudget is how many seats a bot gets: the platform's own, as the
// platform-buttons setting and the bot's own number say, and the ones it
// grants to renters, which the setting does not touch. A bot the daily
// verification blocked gets none.
func (s *Service) seatBudget(ctx context.Context, inst store.Instance, req sponsorv1.SlotsRequest) (owned, offered int, blocked bool, err error) {
	_, blocked, err = s.store.BotQuality(ctx, req.Instance)
	if err != nil {
		return 0, 0, false, s.storeErr("bot quality", err)
	}
	if blocked {
		return 0, 0, true, nil
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return 0, 0, false, s.storeErr("settings", err)
	}
	return platformSeats(st.PlatformButtons, inst), req.OfferedSlots, false, nil
}

// platformSeats is how many of the platform's own buttons a bot carries. A
// free bot's number is its own, zero included; a paid bot's is zero unless the
// platform puts buttons on all bots.
func platformSeats(mode string, inst store.Instance) int {
	switch {
	case mode == adsv1.PlatformOff:
		return 0
	case inst.Free:
		return inst.PlatformSlots
	case mode == adsv1.PlatformAll:
		return max(1, inst.PlatformSlots)
	}
	return 0
}
