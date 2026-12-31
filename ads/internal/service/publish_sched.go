package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// The scheduler (spec §4). Every few minutes: finish what is open (create a
// link, ask, post, take down), then start at most one new post in each chat
// that is active, inside its windows and under its daily cap. Every step is
// stored before the next is taken and keyed by (campaign, chat), so a restart
// or a retried tick never posts twice.

const buttonText = "عضویت"

// PublishTick runs one scheduler pass.
func (s *Service) PublishTick(ctx context.Context) {
	if s.pub == nil {
		return
	}
	s.advancePosts(ctx)
	s.startPosts(ctx)
}

// endReason says why an open post should be taken down now, "" if it should not.
func (s *Service) endReason(p store.PubPost, camp store.Campaign, c store.PubChat, now time.Time) string {
	switch {
	case !now.Before(p.ExpiresAt):
		return "expired"
	case camp.State == store.CampaignRejected || camp.State == store.CampaignDeleted || camp.State == store.CampaignExhausted:
		return "campaign_ended"
	case !camp.Platform() && camp.Remaining() == 0:
		return "campaign_ended"
	case c.State == store.ChatBanned:
		return "chat_banned"
	case c.State == store.ChatDisabled:
		return "chat_disabled"
	case p.State == store.PostAsking && !p.AskExpires.IsZero() && !now.Before(p.AskExpires):
		return "ask_expired"
	}
	return ""
}

func (s *Service) advancePosts(ctx context.Context) {
	posts, err := s.store.PostsIn(ctx, store.PostPending, store.PostAsking, store.PostPosted)
	if err != nil {
		s.log.Error("open posts unreadable", "err", err)
		return
	}
	now := s.now()
	for _, p := range posts {
		camp, err := s.store.Campaign(ctx, p.Campaign)
		if err != nil {
			s.log.Error("post's campaign unreadable", "post", p.ID, "err", err)
			continue
		}
		c, err := s.store.PublisherChat(ctx, p.ChatID)
		if err != nil {
			s.log.Error("post's chat unreadable", "post", p.ID, "err", err)
			continue
		}
		if reason := s.endReason(p, camp, c, now); reason != "" {
			to := store.PostRemoved
			if p.State != store.PostPosted {
				to = store.PostSkipped
			}
			if err := s.finishPost(ctx, p, c, to, reason, now, true); err != nil {
				s.log.Warn("post not taken down; retrying next pass", "post", p.ID, "err", err)
			}
			continue
		}
		if p.State == store.PostPending {
			if err := s.progress(ctx, p, camp, c); err != nil {
				s.log.Warn("post not advanced; retrying next pass", "post", p.ID, "err", err)
			}
		}
	}
}

// finishPost ends a post: takes the ad down when it is up, revokes the link,
// records the end. A failed request leaves the post as it was, to be retried.
func (s *Service) finishPost(ctx context.Context, p store.PubPost, c store.PubChat, to, reason string, at time.Time, act bool) error {
	if act && s.pub != nil {
		if err := s.takeDown(ctx, p, c, reason); err != nil {
			return err
		}
		if err := s.revokeLink(ctx, p, at); err != nil {
			return err
		}
	}
	if _, err := s.store.UpdatePost(ctx, p.ID, store.PostUpdate{State: to, RemovedAt: at, Reason: reason}); err != nil {
		return s.storeErr("post", err)
	}
	kind := adsv1.AuditUnpost
	if to == store.PostSkipped {
		kind = adsv1.AuditAsk
	}
	s.audit(ctx, store.AuditRow{Kind: kind, Campaign: p.Campaign, Chat: p.ChatID, Source: c.Source(), At: at, Detail: to + ": " + reason})
	return nil
}

// takeDown asks the chat's bot to delete the ad, when one is up.
func (s *Service) takeDown(ctx context.Context, p store.PubPost, c store.PubChat, reason string) error {
	if p.State != store.PostPosted || p.MessageID <= 0 || c.Bot == "" {
		return nil
	}
	kind, bot, err := publisherv1.SplitBot(c.Bot)
	if err != nil {
		return err
	}
	_, err = s.pub.Unpost(ctx, kind, bot, publisherv1.UnpostRequest{Campaign: p.Campaign, ChatID: p.ChatID, MessageID: p.MessageID, Reason: reason})
	return err
}

// revokeLink revokes the post's invite link once.
func (s *Service) revokeLink(ctx context.Context, p store.PubPost, at time.Time) error {
	if p.LinkURL == "" || p.LinkRevoked {
		return nil
	}
	camp, err := s.store.Campaign(ctx, p.Campaign)
	if err != nil {
		return s.storeErr("campaign", err)
	}
	if err := s.pub.LinkRevoke(ctx, camp.ChatID, p.LinkURL); err != nil {
		return err
	}
	return s.wrapErr("revoke link", s.store.RevokeLink(ctx, p.Campaign, p.ChatID, at))
}

// progress takes a pending post one step: link, then ask or post.
func (s *Service) progress(ctx context.Context, p store.PubPost, camp store.Campaign, c store.PubChat) error {
	if p.LinkURL == "" {
		name := publisherv1.LinkName(p.Campaign, p.ChatID)
		link, err := s.pub.LinkCreate(ctx, camp.ChatID, name, p.ExpiresAt, false)
		if err != nil {
			return fmt.Errorf("link: %w", err)
		}
		if err := s.store.SaveLink(ctx, p.Campaign, p.ChatID, name, link.URL, p.ExpiresAt); err != nil {
			return s.storeErr("save link", err)
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: p.Campaign, Chat: p.ChatID, Source: c.Source(), Detail: name + " until " + p.ExpiresAt.Format(time.RFC3339)})
		if p, err = s.store.Post(ctx, p.Campaign, p.ChatID); err != nil {
			return s.storeErr("post", err)
		}
	}
	if c.Approval == publisherv1.ApprovalAuto {
		return s.doPost(ctx, p, camp, c)
	}
	kind, bot, err := publisherv1.SplitBot(c.Bot)
	if err != nil {
		return err
	}
	askID := fmt.Sprintf("ask:%d:%d", p.Campaign, p.ChatID)
	lapses := s.now().Add(publisherv1.AskTimeout)
	reply, err := s.pub.Ask(ctx, kind, bot, publisherv1.AskRequest{AskID: askID, Campaign: p.Campaign, ChatID: p.ChatID, Owner: c.Owner,
		ChatTitle: c.Title, Title: camp.Title, ExpiresAt: lapses})
	if err != nil {
		return fmt.Errorf("ask: %w", err)
	}
	if !reply.Delivered {
		return s.finishPost(ctx, p, c, store.PostSkipped, "ask_"+reply.Reason, s.now(), true)
	}
	if _, err := s.store.UpdatePost(ctx, p.ID, store.PostUpdate{State: store.PostAsking, AskID: askID, AskExpires: lapses}); err != nil {
		return s.storeErr("post", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditAsk, Campaign: p.Campaign, Chat: p.ChatID, User: c.Owner, Source: c.Source(), Detail: "asked the owner; lapses " + lapses.Format(time.RFC3339)})
	return nil
}

// doPost asks the chat's bot to publish. The request key is the same every time.
func (s *Service) doPost(ctx context.Context, p store.PubPost, camp store.Campaign, c store.PubChat) error {
	kind, bot, err := publisherv1.SplitBot(c.Bot)
	if err != nil {
		return err
	}
	if p.LinkURL == "" {
		return fmt.Errorf("post %d has no link yet", p.ID)
	}
	reply, err := s.pub.Post(ctx, kind, bot, publisherv1.PostRequest{
		Key: fmt.Sprintf("pub:%d:%d", p.Campaign, p.ChatID), Campaign: p.Campaign, ChatID: p.ChatID,
		Link: p.LinkURL, Title: camp.Title, ButtonText: buttonText, ExpiresAt: p.ExpiresAt})
	if err != nil {
		return fmt.Errorf("post: %w", err)
	}
	return s.markPosted(ctx, p, c, reply.MessageID, s.now())
}

// tehranMidnight is the start of the Tehran calendar day of t.
func tehranMidnight(t time.Time) time.Time {
	y, m, d := t.In(tehran).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, tehran)
}

func (s *Service) postHours(c store.Campaign) time.Duration {
	h := c.PostHours
	if h <= 0 {
		h = adsv1.DefaultPostHours
	}
	return time.Duration(min(h, adsv1.MaxPostHours)) * time.Hour
}

func (s *Service) startPosts(ctx context.Context) {
	chats, err := s.store.ChatsInStates(ctx, store.ChatActive)
	if err != nil {
		s.log.Error("active chats unreadable", "err", err)
		return
	}
	now := s.now()
	for _, c := range chats {
		if err := s.startOne(ctx, c, now); err != nil {
			s.log.Warn("no post started", "chat", c.ID, "err", err)
		}
	}
}

// mayPostNow says whether a chat is in a position to be given a new post:
// big enough, able to post, inside its windows, nothing undecided, under its cap.
func (s *Service) mayPostNow(ctx context.Context, c store.PubChat, now time.Time) (bool, error) {
	minMembers := publisherv1.MinChannelMembers
	if c.Kind == publisherv1.KindGroup {
		minMembers = publisherv1.MinGroupMembers
	}
	if c.Bot == "" || !c.CanPost || c.Members < minMembers || !windowsOpen(c.Windows, now) {
		return false, nil
	}
	open, err := s.store.OpenPosts(ctx, c.ID)
	if err != nil || open > 0 {
		return false, s.wrapErr("open posts", err)
	}
	today, err := s.store.PostsSince(ctx, c.ID, tehranMidnight(now))
	if err != nil || today >= c.DailyCap {
		return false, s.wrapErr("posts today", err)
	}
	return true, nil
}

func (s *Service) startOne(ctx context.Context, c store.PubChat, now time.Time) error {
	if ok, err := s.mayPostNow(ctx, c, now); err != nil || !ok {
		return err
	}
	candidates, err := s.store.PublisherCandidates(ctx, c.ID)
	if err != nil {
		return s.storeErr("candidates", err)
	}
	for _, camp := range candidates {
		if (!camp.Platform() && camp.Remaining() <= 0) || s.advertiserBanned(ctx, camp) {
			continue
		}
		p, _, err := s.store.CreatePost(ctx, camp.ID, c.ID, now, now.Add(s.postHours(camp)))
		if err != nil {
			return s.storeErr("create post", err)
		}
		return s.progress(ctx, p, camp, c)
	}
	return nil
}

func (s *Service) advertiserBanned(ctx context.Context, camp store.Campaign) bool {
	id, err := strconv.ParseInt(strings.TrimPrefix(camp.Advertiser, "user:"), 10, 64)
	if err != nil || id == 0 {
		return false
	}
	banned, _ := s.store.Banned(ctx, adsv1.BanUser, id)
	return banned
}
