package service

// When the member-bot is out of an advertiser's chat, what it saw is valid up
// to then and nothing more counts until it is back and has looked again.

import (
	"context"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// rechecksPerPass paces the re-check after a gap: each one asks Telegram.
const rechecksPerPass = 20

// trackGap opens a gap when a covered chat is found uncovered and closes it
// when it is covered again. valid_until is then the last check that succeeded,
// never the time of noticing; the member service's event, which names the
// moment, is applied by StandingEvent.
func (s *Service) trackGap(ctx context.Context, c store.Campaign, next string, checked time.Time) error {
	now := s.now()
	if next == store.ReadinessCovered {
		// Also ends a gap whose "covered again" never arrived.
		if err := s.store.CloseGap(ctx, c.ChatID, now); err != nil {
			return err
		}
		return s.store.Covered(ctx, c.ID, checked)
	}
	if c.Readiness != store.ReadinessCovered {
		return nil // never seen covered: nothing was counted
	}
	until, err := s.store.CoveredSeen(ctx, c.ID)
	if err != nil {
		return err
	}
	if until.IsZero() || until.After(now) {
		until = now
	}
	opened, err := s.store.OpenGap(ctx, c.ChatID, until, now)
	if opened {
		s.announceGap(ctx, c.ChatID)
	}
	return err
}

// Gap is what the operator is told when a chat's member-bot is out.
type Gap struct {
	store.Gap
	Campaigns []string // the titles running on the chat
}

// OnGap registers the listener for a new gap, once per outage. Call before
// serving.
func (s *Service) OnGap(fn func(context.Context, Gap)) { s.onGap = fn }

func (s *Service) announceGap(ctx context.Context, chat int64) {
	if s.onGap == nil {
		return
	}
	gaps, err := s.store.Gaps(ctx, chat)
	if err != nil || len(gaps) == 0 {
		s.log.Error("gap not announced", "chat", chat, "err", err)
		return
	}
	list, err := s.store.CampaignsByChat(ctx, chat)
	if err != nil {
		s.log.Error("gap: campaigns", "chat", chat, "err", err)
	}
	g := Gap{Gap: gaps[0]}
	for _, c := range list {
		g.Campaigns = append(g.Campaigns, c.Title)
	}
	s.onGap(ctx, g)
}

// StandingEvent applies the member service's word that a chat lost or gained
// coverage, at the time it names, which may be long ago: the member-bot keeps
// the event until this succeeds. Then every campaign on the chat is asked
// about again, as the event is only a nudge for the state now.
func (s *Service) StandingEvent(ctx context.Context, e memberv1.StandingChanged) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	now := s.now()
	at := e.At
	if at.After(now) {
		at = now
	}
	if e.Covered {
		if err := s.store.Returned(ctx, e.ChatID, at); err != nil {
			return s.storeErr("returned", err)
		}
	} else {
		opened, err := s.store.Lost(ctx, e.ChatID, at, now, e.RemovedBy, e.RemovedByName)
		if err != nil {
			return s.storeErr("lost", err)
		}
		if opened {
			s.announceGap(ctx, e.ChatID)
		}
	}
	s.OnStandingChanged(ctx, e.ChatID)
	return nil
}

// RecheckGaps looks again, a few at a time, at the people of chats a
// member-bot is back in. It carries on where it stopped after a restart.
func (s *Service) RecheckGaps(ctx context.Context) {
	if s.member == nil {
		return
	}
	due, err := s.store.DueRechecks(ctx, rechecksPerPass)
	if err != nil {
		s.log.Error("due rechecks", "err", err)
		return
	}
	for _, r := range due {
		asked := s.now()
		in, err := s.member.IsMemberSince(ctx, r.ChatID, r.UserID, r.Since)
		if err != nil {
			if err := s.store.RecheckTried(ctx, r, s.now()); err != nil {
				s.log.Error("recheck not recorded", "err", err)
			}
			continue
		}
		if err := s.store.ApplyRecheck(ctx, r, in, asked, s.now()); err != nil {
			s.log.Error("recheck not recorded", "chat", r.ChatID, "err", err)
		}
	}
}

// view is a campaign as it is listed, with the gap it is in, if any: one that
// lasts, or one whose re-check is not finished.
func (s *Service) view(ctx context.Context, c store.Campaign) adsv1.Campaign {
	out := campaignView(c)
	if c.Kind == store.KindView {
		return out
	}
	if link, ok, err := s.store.SharedLinkOf(ctx, c.ID); err != nil {
		s.log.Error("shared link", "campaign", c.ID, "err", err)
	} else if ok {
		out.JoinURL, out.LinkSource = link.URL, link.Source
		switch {
		case link.State == store.LinkActive:
			out.LinkState = ""
		case link.State == store.LinkAwaitingTest:
			out.LinkState = adsv1.LinkStateAwaitingTest
		case link.Error != "":
			out.LinkState = adsv1.LinkStateFailed
		default:
			out.LinkState = adsv1.LinkStatePending
		}
	}
	gaps, err := s.store.Gaps(ctx, c.ChatID)
	if err != nil {
		s.log.Error("campaign gaps", "campaign", c.ID, "err", err)
		return out
	}
	if len(gaps) == 0 || !gaps[0].RecheckedAt.IsZero() {
		return out
	}
	g := gaps[0]
	out.Gap = &adsv1.CoverageGap{ValidUntil: g.ValidUntil, DetectedAt: g.DetectedAt, Members: g.Members, Checked: g.Done, ToCheck: g.Total}
	if !g.ReturnedAt.IsZero() {
		out.Gap.ReturnedAt = &g.ReturnedAt
	}
	return out
}
