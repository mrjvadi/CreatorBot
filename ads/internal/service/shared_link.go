package service

// The click, the intent and the join request of a campaign's one shared
// link (LAW-ADS-LINK-01).
//
// The origin bot shows a callback button for the slot. On the click it
// publishes the intent (JoinIntent) and only then shows the shared link:
// the ads service checks the bot is really showing the campaign and
// records a ten-minute intent bound to campaign, chat, instance, user and
// the click's nonce, signed with the platform key. When the person asks
// to join, the member-bot asks here before approving (JoinDecide): the
// latest valid intent is consumed, its signature checked, the join
// counted once to that instance and the request approved; with no valid
// intent — an old click, another person's click, a leaked link, an
// organic join — the request stays pending and pays nobody, and a
// duplicate membership is declined and never paid twice. A join reported
// later through the shared link (sharedJoin) counts only with that same
// consumed intent, so the two reports can never pay twice.
//
// Real money stays behind the existing gates (per-instance authentication
// and real Telegram evidence): an instance is still self-declared on this
// bus, so an intent proves a click was recorded for that instance, not
// that the instance itself is who it claims.

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// intentClockSkew is how far a click's own clock may run ahead of ours.
const intentClockSkew = time.Minute

// signIntent is ads' signature over a recorded intent: an intent row that
// did not come through JoinIntent — forged on the bus or written straight
// to the database — does not verify at consumption and pays nobody.
func (s *Service) signIntent(in store.Intent) []byte {
	msg := fmt.Sprintf("ads-join-intent|%d|%d|%s|%s|%d|%s|%d|%d",
		in.Campaign, in.ChatID, in.Instance, in.Kind, in.User, in.Nonce,
		in.IssuedAt.UTC().Unix(), in.ExpiresAt.UTC().Unix())
	return ed25519.Sign(s.cfg.Key, []byte(msg))
}

func (s *Service) intentSigned(in store.Intent) bool {
	return len(in.Signature) == ed25519.SignatureSize &&
		ed25519.Verify(s.cfg.Key.Public().(ed25519.PublicKey), []byte(fmt.Sprintf("ads-join-intent|%d|%d|%s|%s|%d|%s|%d|%d",
			in.Campaign, in.ChatID, in.Instance, in.Kind, in.User, in.Nonce,
			in.IssuedAt.UTC().Unix(), in.ExpiresAt.UTC().Unix())), in.Signature)
}

// JoinIntent records one explicit click in the origin bot
// (evt.v1.sponsor.join.intent). A click from a bot not showing the
// campaign, for another chat, already expired, or replaying a nonce with
// different facts records nothing that can ever be paid.
func (s *Service) JoinIntent(ctx context.Context, e sponsorv1.JoinIntent) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	now := s.now()
	switch {
	case e.ClickedAt.After(now.Add(intentClockSkew)):
		return fault(CodeInvalidArgument, "intent clicked in the future")
	case now.Sub(e.ClickedAt) > sponsorv1.JoinIntentTTL:
		return fault(CodeInvalidArgument, "intent already expired")
	}
	if _, err := s.instance(ctx, e.Instance); err != nil {
		return err
	}
	camp, err := s.store.Campaign(ctx, e.CampaignID)
	if err != nil {
		return s.storeErr("campaign", err)
	}
	// A click on a button shown before the run ended is still recorded:
	// the decision, not the click, turns the person away.
	if camp.Kind != store.KindJoin || camp.State != store.CampaignActive || !camp.Covered() || camp.ChatID != e.ChatID {
		return fault(CodeFailedPrecondition, "campaign %d is not running in chat %d", e.CampaignID, e.ChatID)
	}
	link, ok, err := s.store.SharedLinkOf(ctx, camp.ID)
	if err != nil {
		return s.storeErr("shared link", err)
	}
	if !ok || link.State != store.LinkActive || link.ChatID != camp.ChatID {
		return fault(CodeFailedPrecondition, "campaign %d has no active shared link", e.CampaignID)
	}
	// The click must come from a bot actually showing this campaign: a
	// user of another bot, or a bot inventing clicks for a campaign it
	// does not carry, gets no intent and therefore no attribution.
	kind, err := s.store.PlacementKind(ctx, e.Instance, camp.ChatID)
	if err != nil {
		return s.storeErr("placement", err)
	}
	if kind == "" {
		return fault(CodePermissionDenied, "instance %q is not showing campaign %d", e.Instance, e.CampaignID)
	}
	in := store.Intent{Campaign: camp.ID, ChatID: camp.ChatID, Instance: e.Instance, Kind: kind,
		User: e.UserID, Nonce: e.Nonce, IssuedAt: e.ClickedAt.UTC(), ExpiresAt: e.ClickedAt.UTC().Add(sponsorv1.JoinIntentTTL)}
	in.Signature = s.signIntent(in)
	stored, matches, err := s.store.RecordIntent(ctx, in)
	if err != nil {
		return s.storeErr("intent", err)
	}
	if !matches || stored.ChatID != in.ChatID || stored.Kind != in.Kind {
		return fault(CodeConflict, "intent nonce already used with different facts")
	}
	return nil
}

// JoinDecide answers svc.v1.member.join.decide: the member-bot asks before
// approving a request that came through a shared link. Approval counts
// the join once, to the consumed intent's instance; the answer is
// recorded, so a retry replays it and nothing is consumed or counted
// twice.
func (s *Service) JoinDecide(ctx context.Context, e memberv1.JoinDecideRequest) (memberv1.JoinDecision, error) {
	if err := e.Validate(); err != nil {
		return memberv1.JoinDecision{}, fault(CodeInvalidArgument, "%v", err)
	}
	if e.RequestedAt.After(s.now().Add(sponsorv1.JoinIntentTTL)) {
		// Dated far in the future: forged (the member-bot already refuses
		// anything over a minute ahead; this is the second wall). It
		// consumes no intent and is recorded nowhere, so the real request
		// still decides later.
		return memberv1.JoinDecision{}, fault(CodeInvalidArgument, "join request dated in the future")
	}
	if prev, ok, err := s.store.JoinRequestDecision(ctx, e.ChatID, e.UserID, e.LinkURL, e.RequestedAt); err != nil {
		return memberv1.JoinDecision{}, s.storeErr("join request", err)
	} else if ok {
		return s.decisionOf(ctx, prev), nil
	}
	decide := func(row store.JoinRequestRow) (memberv1.JoinDecision, error) {
		stored, _, err := s.store.RecordJoinRequest(ctx, row)
		if err != nil {
			return memberv1.JoinDecision{}, s.storeErr("join request", err)
		}
		return s.decisionOf(ctx, stored), nil
	}
	pending := func(campaign int64, reason string) (memberv1.JoinDecision, error) {
		return decide(store.JoinRequestRow{Campaign: campaign, ChatID: e.ChatID, User: e.UserID,
			LinkURL: e.LinkURL, LinkName: e.LinkName, Decision: string(memberv1.JoinPending), Reason: reason, At: e.RequestedAt})
	}

	link, ok, err := s.sharedLinkFor(ctx, e.LinkName, e.LinkURL)
	if err != nil {
		return memberv1.JoinDecision{}, err
	}
	if !ok {
		// Not a campaign's link: a leaked, foreign or forged one. It
		// approves nothing and pays nobody.
		return pending(0, "unknown_link")
	}
	if link.ChatID != e.ChatID {
		return pending(link.Campaign, "chat_mismatch")
	}
	camp, err := s.store.Campaign(ctx, link.Campaign)
	if err != nil {
		return memberv1.JoinDecision{}, s.storeErr("campaign", err)
	}
	if camp.ChatID != e.ChatID || camp.Kind != store.KindJoin {
		return pending(link.Campaign, "chat_mismatch")
	}
	if link.State == store.LinkAwaitingTest {
		// The proving request: a real join request, through the
		// advertiser's registered link, in the campaign's chat. The link
		// becomes active; this request itself has no intent (the link was
		// shown to nobody) and pays nobody.
		verified, err := s.store.VerifyAdvertiserLink(ctx, link.ID, s.now())
		if err != nil {
			return memberv1.JoinDecision{}, s.storeErr("verify advertiser link", err)
		}
		if verified {
			s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: camp.ID, Chat: camp.ChatID, User: e.UserID,
				Detail: "advertiser link proved by a join request"})
		}
		return pending(camp.ID, "link_verified")
	}
	if link.State != store.LinkActive {
		return pending(camp.ID, "link_not_active")
	}
	if camp.State != store.CampaignActive {
		// Paused or exhausted: the request waits and the intent is not
		// consumed; nothing is owed for it.
		return pending(camp.ID, "campaign_not_active")
	}
	// While no member-bot could see the chat, nothing is counted: the
	// request waits, the intent is not consumed, and no money is owed. A
	// late request from before the loss first corrects an estimated gap,
	// exactly as a late join report does.
	if err := s.store.ProvenSeen(ctx, e.ChatID, e.RequestedAt); err != nil {
		return memberv1.JoinDecision{}, s.storeErr("gap", err)
	}
	if gap, err := s.store.InGap(ctx, e.ChatID, e.RequestedAt); err != nil {
		return memberv1.JoinDecision{}, s.storeErr("gap", err)
	} else if gap {
		return pending(camp.ID, "coverage_gap")
	}
	// A retry of this very request whose first decision consumed the
	// intent but was not recorded (a crash between counting and
	// recording): the consumed intent is this request's own, so the
	// decision is replayed and counted once, never declined as a
	// duplicate and never left pending with its intent spent.
	intent, ok, err := s.store.ConsumedIntent(ctx, camp.ID, camp.ChatID, e.UserID)
	if err != nil {
		return memberv1.JoinDecision{}, s.storeErr("intent", err)
	}
	ok = ok && intent.ConsumedAt.Equal(e.RequestedAt) && s.intentSigned(intent)
	if !ok {
		if inside, err := s.store.CountedInside(ctx, e.ChatID, e.UserID); err != nil {
			return memberv1.JoinDecision{}, s.storeErr("membership", err)
		} else if inside {
			return decide(store.JoinRequestRow{Campaign: camp.ID, ChatID: e.ChatID, User: e.UserID,
				LinkURL: e.LinkURL, LinkName: e.LinkName, Decision: string(memberv1.JoinDecline),
				Reason: "already_counted", At: e.RequestedAt})
		}
		intent, ok, err = s.store.ConsumeIntent(ctx, camp.ID, camp.ChatID, e.UserID, e.RequestedAt)
		if err != nil {
			return memberv1.JoinDecision{}, s.storeErr("intent", err)
		}
		if !ok {
			return pending(camp.ID, "no_intent")
		}
	}
	if !s.intentSigned(intent) {
		if err := s.store.VoidIntent(ctx, intent.ID, s.now()); err != nil {
			s.log.Error("forged intent not voided", "intent", intent.ID, "err", err)
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditVoid, Campaign: camp.ID, Chat: camp.ChatID, User: e.UserID,
			Detail: "join intent signature does not verify"})
		return pending(camp.ID, "intent_forged")
	}
	if camp.Stopped {
		// The run ended (a cap, or its end time) or has not started: the
		// person is turned away, recorded as a void stay exactly as a
		// reported join was, and declined — never approved unpaid.
		join := publisherv1.Join{Bot: e.Bot, AdvertiserChat: e.ChatID, Campaign: camp.ID, User: e.UserID,
			Link: link.Name, LinkURL: e.LinkURL, At: e.RequestedAt}
		j := store.PubJoin{Source: intent.Instance, Chat: e.ChatID, User: e.UserID, At: e.RequestedAt,
			Link: link.Name, Via: "bot", Kind: intent.Kind}
		if err := s.countJoin(ctx, join, j, camp.ID, 0, "turned away: the campaign run is not open"); err != nil {
			return memberv1.JoinDecision{}, err
		}
		return decide(store.JoinRequestRow{Campaign: camp.ID, ChatID: e.ChatID, User: e.UserID,
			LinkURL: e.LinkURL, LinkName: e.LinkName, IntentID: intent.ID,
			Decision: string(memberv1.JoinDecline), Reason: "after_end", At: e.RequestedAt})
	}
	// Counted here, at the approval: the member-bot reports no separate
	// join for a shared link, and a later report through it finds this
	// same consumed intent and counts nothing twice.
	join := publisherv1.Join{Bot: e.Bot, AdvertiserChat: e.ChatID, Campaign: camp.ID, User: e.UserID,
		Link: link.Name, LinkURL: e.LinkURL, At: e.RequestedAt}
	j := store.PubJoin{Source: intent.Instance, Chat: e.ChatID, User: e.UserID, At: e.RequestedAt,
		Link: link.Name, Via: "bot", Kind: intent.Kind}
	if err := s.countJoin(ctx, join, j, camp.ID, 0,
		"joined "+strconv.FormatInt(e.ChatID, 10)+" through the shared link, intent "+strconv.FormatInt(intent.ID, 10)); err != nil {
		return memberv1.JoinDecision{}, err
	}
	return decide(store.JoinRequestRow{Campaign: camp.ID, ChatID: e.ChatID, User: e.UserID,
		LinkURL: e.LinkURL, LinkName: e.LinkName, IntentID: intent.ID,
		Decision: string(memberv1.JoinApprove), Reason: "attributed", At: e.RequestedAt})
}

// decisionOf turns a stored row back into the wire answer; an approval
// names the attribution it consumed, as the member-bot requires.
func (s *Service) decisionOf(ctx context.Context, row store.JoinRequestRow) memberv1.JoinDecision {
	out := memberv1.JoinDecision{Action: memberv1.JoinAction(row.Decision), Reason: row.Reason, CampaignID: row.Campaign}
	if row.Decision == string(memberv1.JoinApprove) && row.IntentID > 0 {
		out.AttributionID = strconv.FormatInt(row.IntentID, 10)
	}
	return out
}

// sharedLinkFor finds the live shared link a request or join came through:
// by URL (an advertiser's link, or a system link whose name was not
// reported), and by the ad:<campaign> name when the URL is not the one on
// record. A name and a URL that point at different campaigns match
// nothing: that request is forged or confused, and pays nobody.
func (s *Service) sharedLinkFor(ctx context.Context, name, url string) (store.SharedLink, bool, error) {
	byURL, okURL, err := s.store.SharedLinkByURL(ctx, url)
	if err != nil {
		return store.SharedLink{}, false, s.storeErr("shared link", err)
	}
	if publisherv1.IsSharedLink(name) {
		campaign, _, err := publisherv1.ParseLinkName(name)
		if err != nil {
			return store.SharedLink{}, false, nil
		}
		byName, okName, err := s.store.SharedLinkOf(ctx, campaign)
		if err != nil {
			return store.SharedLink{}, false, s.storeErr("shared link", err)
		}
		switch {
		case okURL && okName && byURL.ID != byName.ID:
			return store.SharedLink{}, false, nil
		case okName && byName.Source == store.LinkSourceSystem:
			// A system link is its name; a different URL under that name
			// is not the link the system made.
			if okURL && byURL.ID == byName.ID {
				return byName, true, nil
			}
			if url != "" && byName.URL != "" && url != byName.URL {
				return store.SharedLink{}, false, nil
			}
			return byName, true, nil
		case okURL:
			return byURL, true, nil
		default:
			return store.SharedLink{}, false, nil
		}
	}
	return byURL, okURL, nil
}

// sharedJoin handles a join or leave the member-bot saw through a
// campaign's shared link. A join counts only when an approved join request
// consumed an intent for this person; the intent's instance is paid, once,
// however often the join is reported.
func (s *Service) sharedJoin(ctx context.Context, e publisherv1.Join) error {
	link, ok, err := s.sharedLinkFor(ctx, e.Link, e.LinkURL)
	if err != nil {
		return err
	}
	if !ok {
		if e.Left {
			// A leave is a leave whichever link they came through.
			_, err := s.store.RecordLeave(ctx, e.AdvertiserChat, e.User, e.At, "")
			return s.storeErr("leave", err)
		}
		s.log.Warn("join through an unknown shared link counts for nobody", "chat", e.AdvertiserChat, "user", e.User)
		return nil
	}
	if link.ChatID != e.AdvertiserChat {
		return fault(CodeInvalidArgument, "shared link of campaign %d is not for chat %d", link.Campaign, e.AdvertiserChat)
	}
	camp, err := s.store.Campaign(ctx, link.Campaign)
	if err != nil {
		return s.storeErr("campaign", err)
	}
	if camp.ChatID != e.AdvertiserChat || camp.Kind != store.KindJoin {
		return fault(CodeInvalidArgument, "campaign %d is not about chat %d", link.Campaign, e.AdvertiserChat)
	}
	if e.Left {
		left, err := s.store.RecordLeave(ctx, e.AdvertiserChat, e.User, e.At, "")
		if err != nil {
			return s.storeErr("leave", err)
		}
		if left {
			s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLeave, Campaign: camp.ID, User: e.User, At: e.At,
				Detail: "left " + strconv.FormatInt(e.AdvertiserChat, 10)})
		}
		return nil
	}
	intent, ok, err := s.store.ConsumedIntent(ctx, camp.ID, camp.ChatID, e.User)
	if err != nil {
		return s.storeErr("intent", err)
	}
	if !ok {
		// Inside without an approved, attributed request: organic, a
		// leaked link, or an admin approved a pending request. No money.
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditVoid, Campaign: camp.ID, Chat: camp.ChatID, User: e.User, At: e.At,
			Detail: "joined through the shared link with no consumed intent"})
		return nil
	}
	name := e.Link
	if name == "" {
		name = link.Name
	}
	j := store.PubJoin{Source: intent.Instance, Chat: e.AdvertiserChat, User: e.User, At: e.At,
		Link: name, Via: "bot", Kind: intent.Kind,
		Thin: e.IsBot || (!e.HasUsername && !e.IsPremium)}
	return s.countJoin(ctx, e, j, camp.ID, 0, "joined "+strconv.FormatInt(e.AdvertiserChat, 10)+" through the shared link, intent "+strconv.FormatInt(intent.ID, 10))
}

// SetCampaignLink answers svc.v1.ads.campaign.link: the advertiser's own
// shared link, or empty to let the system make the campaign's one link.
func (s *Service) SetCampaignLink(ctx context.Context, req adsv1.SetCampaignLink) (adsv1.Campaign, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.Campaign{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Campaign{}, fault(CodeInvalidArgument, "%v", err)
	}
	if req.User == "" {
		if err := s.operator(ctx, req.Caller); err != nil {
			return adsv1.Campaign{}, err
		}
	}
	camp, err := s.mine(ctx, req.ID, req.User)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	if camp.Kind != store.KindJoin {
		return adsv1.Campaign{}, fault(CodeFailedPrecondition, "campaign %d is not a join campaign", req.ID)
	}
	if err := s.registerLink(ctx, camp, strings.TrimSpace(req.JoinURL)); err != nil {
		return adsv1.Campaign{}, err
	}
	camp, err = s.store.Campaign(ctx, camp.ID)
	if err != nil {
		return adsv1.Campaign{}, s.storeErr("campaign", err)
	}
	return s.view(ctx, camp), nil
}

// registerLink puts a campaign on the advertiser's link (awaiting its
// proving join request) or back on a system-made one.
func (s *Service) registerLink(ctx context.Context, camp store.Campaign, joinURL string) error {
	now := s.now()
	if joinURL == "" {
		if err := s.store.DropSharedLink(ctx, camp.ID, now); err != nil {
			return s.storeErr("shared link", err)
		}
		if err := s.store.EnsureSystemLink(ctx, camp.ID, camp.ChatID, publisherv1.SharedLinkName(camp.ID), now); err != nil {
			return s.storeErr("shared link", err)
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: camp.ID, Chat: camp.ChatID, Detail: "system shared link requested"})
		return nil
	}
	if _, err := s.store.RegisterAdvertiserLink(ctx, camp.ID, camp.ChatID, joinURL, now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return fault(CodeConflict, "that link is already another campaign's shared link")
		}
		return s.storeErr("advertiser link", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLink, Campaign: camp.ID, Chat: camp.ChatID, Detail: "advertiser shared link registered, awaiting a proving join request"})
	return nil
}
