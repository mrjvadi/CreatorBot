package service

// The join links of the platform's campaigns. Every bot that shows a join
// campaign gets its own named link, made by the member-bot ahead of the
// product's request, and a join is money only when the member-bot reports it
// through that link.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/store"
)

const (
	// linksPerPass bounds one MakeLinks pass; a pass asks a chat once, so the
	// pass interval is also the pace of links per chat.
	linksPerPass = 5
	// linkLease holds a claimed link back from other passes and instances.
	linkLease    = 30 * time.Second
	linkRetryMax = time.Hour
	// linkGivesWay is after how many failures a bot's seat goes to another
	// campaign while this link is still retried.
	linkGivesWay = 3
	// linkIdle is how long a bot may not show a campaign before its link is
	// taken back: removed bots and rotated-out campaigns.
	linkIdle = 7 * 24 * time.Hour
	// lostRightGrace and absentGrace are how long a link's maker may be seen
	// without the right, or not seen at all (restarting, unhealthy), before
	// the link is taken for broken.
	lostRightGrace = time.Minute
	absentGrace    = 10 * time.Minute
	revokeTries    = 5
	// legacyLag is added to the slots TTL: how long after a bot's first own
	// link a product's check is still believed to come from the legacy one.
	legacyLag = 10 * time.Minute
)

// linkFailed is the stored reason of an attempt that brought no link.
const (
	linkFailed  = "link_failed"
	linkLimited = "link_limit"
)

func linkBackoff(attempts int) time.Duration {
	if attempts > 7 {
		return linkRetryMax
	}
	return min(linkLease<<attempts, linkRetryMax)
}

// retryAfter is how long the member service said Telegram wants it to wait.
func retryAfter(err error) time.Duration {
	var e *errorsv1.Error
	if !errors.As(err, &e) {
		return 0
	}
	n, _ := strconv.Atoi(e.Details[memberv1.DetailRetryAfter])
	return time.Duration(n) * time.Second
}

// MakeLinks makes the links bots are waiting for. A failure leaves the link
// waiting; it is tried again later, and no sooner than Telegram asked.
func (s *Service) MakeLinks(ctx context.Context) {
	if s.pub == nil {
		return
	}
	now := s.now()
	due, err := s.store.DueLinks(ctx, now, now.Add(linkLease), linksPerPass)
	if err != nil {
		s.log.Error("due links", "err", err)
		return
	}
	for _, l := range due {
		if until, full := s.linksFull(l.ChatID, now); full {
			if err := s.store.LinkFailed(ctx, l.ID, linkLimited, until); err != nil {
				s.log.Error("link failure not recorded", "link", l.ID, "err", err)
			}
			continue
		}
		name := publisherv1.BotLinkName(l.Campaign, l.ID)
		rep, err := s.pub.LinkCreate(ctx, l.ChatID, name, time.Time{})
		if err == nil && !strings.HasPrefix(rep.URL, "https://t.me/") {
			err = fmt.Errorf("member service answered without a telegram link")
		}
		if err != nil {
			s.log.Warn("link not made", "campaign", l.Campaign, "instance", l.Instance, "chat", l.ChatID, "err", err)
			if errorsv1.Reason(err) == memberv1.ReasonLinkLimit {
				s.makeRoom(ctx, l, now)
				continue
			}
			wait := linkBackoff(l.Attempts)
			if told := retryAfter(err); told > 0 {
				if err := s.store.DelayChat(ctx, l.ChatID, now.Add(told)); err != nil {
					s.log.Error("link delay not recorded", "chat", l.ChatID, "err", err)
				}
				wait = max(wait, told)
			}
			if err := s.store.LinkFailed(ctx, l.ID, linkFailed, now.Add(wait)); err != nil {
				s.log.Error("link failure not recorded", "link", l.ID, "err", err)
			}
			continue
		}
		if err := s.store.LinkMade(ctx, l.ID, rep.URL, rep.Bot, now); err != nil {
			s.log.Error("link not saved", "link", l.ID, "err", err)
			continue
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: l.Campaign, Chat: l.ChatID, Source: l.Instance, Detail: "join link " + name})
	}
}

// OnLinkLimit registers the listener for a chat that ran out of invite links.
// Call before serving.
func (s *Service) OnLinkLimit(fn func(ctx context.Context, chat int64, revoked int)) {
	s.onLinkLimit = fn
}

func (s *Service) linksFull(chat int64, now time.Time) (time.Time, bool) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	until, ok := s.linkFull[chat]
	return until, ok && now.Before(until)
}

// makeRoom handles Telegram refusing a link because there are too many: the
// ones shown longest ago are revoked, the chat is left alone for a while, and
// the operator is told. At most once per linkRetryMax per chat, so a cap that
// revoking does not lift costs one request an hour.
func (s *Service) makeRoom(ctx context.Context, l store.Link, now time.Time) {
	until := now.Add(linkRetryMax)
	s.linkMu.Lock()
	if s.linkFull == nil {
		s.linkFull = map[int64]time.Time{}
	}
	s.linkFull[l.ChatID] = until
	s.linkMu.Unlock()

	n, err := s.store.EvictIdle(ctx, l.ChatID, now.Add(-linkRetryMax), now, linksPerPass)
	if err != nil {
		s.log.Error("links not evicted", "chat", l.ChatID, "err", err)
	}
	if err := s.store.DelayChat(ctx, l.ChatID, until); err != nil {
		s.log.Error("link delay not recorded", "chat", l.ChatID, "err", err)
	}
	if err := s.store.LinkFailed(ctx, l.ID, linkLimited, until); err != nil {
		s.log.Error("link failure not recorded", "link", l.ID, "err", err)
	}
	s.log.Error("a chat has too many invite links", "chat", l.ChatID, "revoking", n)
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: l.Campaign, Chat: l.ChatID, Source: l.Instance,
		Detail: "too many invite links: revoking " + strconv.Itoa(n)})
	if s.onLinkLimit != nil {
		s.onLinkLimit(ctx, l.ChatID, n)
	}
}

// MaintainLinks drops the links that are no longer wanted or no longer work,
// and takes dropped ones back in Telegram. Best effort: nothing waits for it.
func (s *Service) MaintainLinks(ctx context.Context) {
	now := s.now()
	if err := s.store.DropUnwanted(ctx, now.Add(-linkIdle), now); err != nil {
		s.log.Error("unwanted links", "err", err)
	}
	s.checkMakers(ctx, 0)
	s.revokeLinks(ctx)
}

// checkMakers drops the links whose maker can no longer invite in the chat:
// Telegram stops them working. Another covering bot makes new ones. chat 0
// means every chat.
func (s *Service) checkMakers(ctx context.Context, chat int64) {
	if s.standing == nil {
		return
	}
	links, err := s.store.MadeLinks(ctx, chat)
	if err != nil {
		s.log.Error("made links", "err", err)
		return
	}
	var (
		info  clients.StandingInfo
		asked int64
		ok    bool
	)
	now := s.now()
	for _, l := range links {
		if l.ChatID != asked {
			asked = l.ChatID
			info, err = s.standing.Standing(ctx, asked)
			if ok = err == nil; !ok {
				s.log.Warn("link maker not checked", "chat", asked, "err", err)
			}
		}
		if !ok {
			continue
		}
		var err error
		grace := absentGrace
		switch {
		case slices.Contains(info.Bots, l.Bot):
			if !l.MissingSince.IsZero() {
				err = s.store.SetMissing(ctx, l.ID, time.Time{})
			}
		default:
			if slices.Contains(info.NoRight, l.Bot) {
				grace = lostRightGrace
			}
			switch {
			case l.MissingSince.IsZero():
				err = s.store.SetMissing(ctx, l.ID, now)
			case now.Sub(l.MissingSince) >= grace:
				if err = s.store.DropLink(ctx, l.ID, now); err == nil {
					s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: l.Campaign, Chat: l.ChatID, Source: l.Instance,
						Detail: "join link stopped working: " + l.Bot + " cannot invite"})
					// Queued at once, not when the bot next asks.
					err = s.store.WantLink(ctx, l.Instance, l.Campaign, l.ChatID, l.Kind, now)
				}
			}
		}
		if err != nil {
			s.log.Error("link maker not recorded", "link", l.ID, "err", err)
		}
	}
}

func (s *Service) revokeLinks(ctx context.Context) {
	if s.pub == nil {
		return
	}
	now := s.now()
	list, err := s.store.ToRevoke(ctx, now, 4*linksPerPass)
	if err != nil {
		s.log.Error("links to revoke", "err", err)
		return
	}
	for _, l := range list {
		err := s.pub.LinkRevoke(ctx, l.ChatID, l.URL)
		switch {
		case err == nil:
			err = s.store.Revoked(ctx, l.ID, now)
		case l.Attempts+1 >= revokeTries:
			// Only the bot that made a link may revoke it; one that lost its
			// right never can.
			s.log.Warn("giving up revoking a link", "link", l.ID, "chat", l.ChatID, "err", err)
			err = s.store.Revoked(ctx, l.ID, now)
		default:
			s.log.Warn("link not revoked", "link", l.ID, "chat", l.ChatID, "err", err)
			err = s.store.LinkFailed(ctx, l.ID, "revoke_failed", now.Add(max(linkBackoff(l.Attempts), retryAfter(err))))
		}
		if err != nil {
			s.log.Error("revocation not recorded", "link", l.ID, "err", err)
		}
	}
}

// botJoin handles a join or a leave the member-bot saw through a bot's link:
// the only thing that counts a member for a bot.
func (s *Service) botJoin(ctx context.Context, e publisherv1.Join) error {
	link, ok, err := s.store.LinkByID(ctx, e.Chat)
	if err != nil {
		return s.storeErr("link", err)
	}
	if !ok || link.Campaign != e.Campaign || link.ChatID != e.AdvertiserChat {
		return fault(CodeInvalidArgument, "no such link: campaign %d, link %d, chat %d", e.Campaign, e.Chat, e.AdvertiserChat)
	}
	camp, err := s.store.Campaign(ctx, e.Campaign)
	if err != nil {
		return s.storeErr("campaign", err)
	}
	if camp.ChatID != e.AdvertiserChat || camp.Kind != store.KindJoin {
		return fault(CodeInvalidArgument, "campaign %d is not about chat %d", e.Campaign, e.AdvertiserChat)
	}
	if e.Left {
		left, err := s.store.RecordLeave(ctx, e.AdvertiserChat, e.User, e.At, link.Instance)
		if err != nil {
			return s.storeErr("leave", err)
		}
		if left {
			s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLeave, Campaign: camp.ID, User: e.User, Source: link.Instance, At: e.At,
				Detail: "left " + strconv.FormatInt(e.AdvertiserChat, 10)})
		}
		return nil
	}
	j := store.PubJoin{Source: link.Instance, Chat: e.AdvertiserChat, User: e.User, At: e.At, Link: e.Link, Via: "bot", Kind: link.Kind,
		Thin: e.IsBot || (!e.HasUsername && !e.IsPremium)}
	return s.countJoin(ctx, e, j, camp.ID, 0, joinDetail(e, store.PubPost{}))
}

// countJoin records one join reported through a link and judges who joined.
// chat is the publisher's chat, 0 for a bot.
func (s *Service) countJoin(ctx context.Context, e publisherv1.Join, j store.PubJoin, campaign, chat int64, detail string) error {
	var err error
	if j.VoidReason, err = s.joinVoid(ctx, e); err != nil {
		return err
	}
	created, counted, err := s.store.RecordPubJoin(ctx, j)
	if err != nil {
		return s.storeErr("join", err)
	}
	if !counted {
		return nil // already counted for another source
	}
	row := store.AuditRow{Campaign: campaign, Chat: chat, User: e.User, Source: j.Source}
	if created {
		a := row
		a.Kind, a.At, a.Detail = adsv1.AuditJoin, e.At, detail
		s.audit(ctx, a)
	}
	if j.VoidReason != "" {
		row.Kind, row.Detail = adsv1.AuditVoid, j.VoidReason
		s.audit(ctx, row)
		return nil
	}
	return s.judgeJoiner(ctx, e.User, j.Source, e.AdvertiserChat, campaign, chat)
}
