package service

import (
	"context"
	"errors"
	"sync"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/store"
)

// Member-bot readiness. The member-bot can count a chat's joins only while
// one of its pool bots is an administrator there with the right to invite. A
// campaign whose chat is not covered is never placed on a bot and spends
// nothing (slots and settlement both read store.Campaign.Placeable/Covered),
// so an advertiser is never charged for joins nobody can see.
//
// This decides whether money may move, so it fails closed: a campaign is
// covered only on a positive answer, and when the member service cannot be
// asked the last known state stands — never a guess in either direction.

// standingTTL is how long one chat's answer is reused, so a page full of
// campaigns on one channel asks once.
const standingTTL = time.Minute

// suggestCount is how many least-loaded bots an advertiser is shown.
const suggestCount = 3

var errNoStanding = errors.New("service: no member standing client")

type cachedStanding struct {
	info clients.StandingInfo
	at   time.Time
}

type standingCache struct {
	mu sync.Mutex
	m  map[int64]cachedStanding
}

func (c *standingCache) get(chat int64, now time.Time) (clients.StandingInfo, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[chat]
	if !ok || now.Sub(e.at) >= standingTTL || now.Before(e.at) {
		return clients.StandingInfo{}, time.Time{}, false
	}
	return e.info, e.at, true
}

func (c *standingCache) put(chat int64, info clients.StandingInfo, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[int64]cachedStanding{}
	}
	c.m[chat] = cachedStanding{info: info, at: now}
}

func (c *standingCache) drop(chat int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, chat)
}

// SetStanding wires the member service. Call before serving.
func (s *Service) SetStanding(c clients.Standing) { s.standing = c }

// OnReadiness registers the listener for readiness transitions of an
// advertiser's campaign: becoming uncovered (with the bots to add) and, after
// having been uncovered, becoming covered. Call before serving.
func (s *Service) OnReadiness(fn func(context.Context, adsv1.Campaign, adsv1.Readiness)) {
	s.onReadiness = fn
}

func (s *Service) standingOf(ctx context.Context, chat int64, force bool) (clients.StandingInfo, time.Time, error) {
	if s.standing == nil {
		return clients.StandingInfo{}, time.Time{}, errNoStanding
	}
	if !force {
		if info, at, ok := s.readiness.get(chat, s.now()); ok {
			return info, at, nil
		}
	}
	info, err := s.standing.Standing(ctx, chat)
	if err != nil {
		return clients.StandingInfo{}, time.Time{}, err
	}
	at := s.now()
	s.readiness.put(chat, info, at)
	return info, at, nil
}

// refreshReadiness asks about the campaign's chat and records the answer. It
// returns the campaign as it now stands and whether the member service
// answered; when it did not, the campaign is returned untouched.
func (s *Service) refreshReadiness(ctx context.Context, c store.Campaign, force bool) (store.Campaign, bool) {
	if c.Kind == store.KindView {
		return c, true // no chat to watch: a view is counted by the product that showed it
	}
	info, checked, err := s.standingOf(ctx, c.ChatID, force)
	if err != nil {
		if !errors.Is(err, errNoStanding) {
			s.log.Warn("member standing unknown; keeping the last state", "campaign", c.ID, "chat", c.ChatID, "readiness", c.Readiness, "err", err)
		}
		return c, false
	}
	next := store.ReadinessNeeds
	if info.Covered {
		next = store.ReadinessCovered
	}
	// The gap is opened and closed before the readiness is recorded, so a
	// failure here is tried again by the next check.
	if err := s.trackGap(ctx, c, next, checked); err != nil {
		s.log.Error("coverage gap not recorded", "campaign", c.ID, "chat", c.ChatID, "err", err)
		return c, false
	}
	if next == c.Readiness {
		return c, true
	}
	prev, err := s.store.SetReadiness(ctx, c.ID, next, s.now())
	if err != nil {
		s.log.Error("readiness not recorded", "campaign", c.ID, "err", err)
		return c, false
	}
	c.Readiness = next
	if prev != next {
		s.announceReadiness(ctx, c, prev)
	}
	return c, true
}

// announceReadiness tells the advertiser, once per transition. The platform's
// own campaigns have nobody to tell.
func (s *Service) announceReadiness(ctx context.Context, c store.Campaign, prev string) {
	if s.onReadiness == nil || c.Platform() {
		return
	}
	switch {
	case c.Readiness == store.ReadinessNeeds:
		s.onReadiness(ctx, s.view(ctx, c), s.readinessOf(ctx, c, true))
	case c.Readiness == store.ReadinessCovered && prev == store.ReadinessNeeds:
		s.onReadiness(ctx, s.view(ctx, c), s.readinessOf(ctx, c, true))
	}
}

// readinessOf builds the answer for a campaign: the bots to add when it is not
// covered. unavailable stays false only when the suggestions could be had.
func (s *Service) readinessOf(ctx context.Context, c store.Campaign, answered bool) adsv1.Readiness {
	out := adsv1.Readiness{ID: c.ID, State: c.Readiness, Bots: []adsv1.MemberBot{}, Unavailable: !answered, CheckedAt: c.ReadinessAt}
	if c.Covered() || s.standing == nil {
		return out
	}
	bots, err := s.standing.Suggest(ctx, suggestCount)
	if err != nil {
		s.log.Warn("member suggestions unavailable", "err", err)
		out.Unavailable = true
		return out
	}
	for _, b := range bots {
		out.Bots = append(out.Bots, adsv1.MemberBot{Username: b.Username, Chats: b.Chats, ChecksPerHour: b.ChecksPerHour, AddURL: b.AddURL})
	}
	return out
}

// checkable is every state in which a campaign still wants to run.
func checkable(c store.Campaign) bool {
	switch c.State {
	case store.CampaignPending, store.CampaignActive, store.CampaignPaused, store.CampaignExhausted:
		return true
	}
	return false
}

// Sweep re-asks about every live campaign; run it every few minutes so a bot
// removed from a channel stops the campaign's placement and spending.
func (s *Service) Sweep(ctx context.Context) {
	if s.standing == nil {
		return
	}
	list, err := s.store.Campaigns(ctx)
	if err != nil {
		s.log.Error("readiness sweep: campaigns", "err", err)
		return
	}
	for _, c := range list {
		if checkable(c) {
			s.refreshReadiness(ctx, c, false)
		}
	}
}

// OnStandingChanged reacts to the member service's event: every campaign on
// that chat is asked about again at once, bypassing the cache. The event is a
// nudge to look, not an answer to trust (StandingEvent keeps the history).
func (s *Service) OnStandingChanged(ctx context.Context, chat int64) {
	s.readiness.drop(chat)
	list, err := s.store.CampaignsByChat(ctx, chat)
	if err != nil {
		s.log.Error("standing changed: campaigns", "chat", chat, "err", err)
		return
	}
	for _, c := range list {
		s.refreshReadiness(ctx, c, true)
	}
	s.checkMakers(ctx, chat)
}

// Readiness answers svc.v1.ads.campaign.readiness: the advertiser (User set)
// on their own campaign, or an operator on any. Recheck skips the cache.
func (s *Service) Readiness(ctx context.Context, req adsv1.ReadinessRequest) (adsv1.Readiness, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Readiness{}, err
	}
	if req.ID <= 0 {
		return adsv1.Readiness{}, fault(CodeInvalidArgument, "id is required")
	}
	if req.User == "" {
		if err := s.operator(ctx, req.Caller); err != nil {
			return adsv1.Readiness{}, err
		}
	}
	c, err := s.mine(ctx, req.ID, req.User)
	if err != nil {
		return adsv1.Readiness{}, err
	}
	c, answered := s.refreshReadiness(ctx, c, req.Recheck)
	return s.readinessOf(ctx, c, answered), nil
}

// MemberPool answers svc.v1.ads.member.pool: the pool's bots for operators.
func (s *Service) MemberPool(ctx context.Context, req adsv1.AdminRequest) (adsv1.MemberPool, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.MemberPool{}, err
	}
	out := adsv1.MemberPool{Bots: []adsv1.PoolBot{}}
	if s.standing == nil {
		out.Unavailable = true
		return out, nil
	}
	bots, err := s.standing.Pool(ctx)
	if err != nil {
		s.log.Warn("member pool unavailable", "err", err)
		out.Unavailable = true
		return out, nil
	}
	for _, b := range bots {
		out.Bots = append(out.Bots, adsv1.PoolBot{Username: b.Username, Chats: b.Chats, ChecksPerHour: b.ChecksPerHour, Healthy: b.Healthy})
	}
	return out, nil
}
