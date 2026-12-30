package service

import (
	"context"
	"fmt"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// assess scores one source from what the store holds, without writing anything.
func (s *Service) assess(ctx context.Context, source string, now time.Time) (trust.Result, error) {
	since := now.Add(-scoreWindow)
	stats, err := s.store.TrustStats(ctx, source, since, now, trust.ShortStaySeconds, trust.BurstBucketSeconds, trust.FarmThreshold)
	if err != nil {
		return trust.Result{}, s.storeErr("trust stats", err)
	}
	joins, err := s.store.SourceObs(ctx, source, since)
	if err != nil {
		return trust.Result{}, s.storeErr("source observations", err)
	}
	seen := map[int64]bool{}
	var users []int64
	for _, o := range joins {
		if !seen[o.User] {
			seen[o.User] = true
			users = append(users, o.User)
		}
	}
	byUser, err := s.store.UserObs(ctx, users, since)
	if err != nil {
		return trust.Result{}, s.storeErr("user observations", err)
	}
	in := trust.Input{Kind: sourceKindOf(source), Stats: trust.Stats(stats), Joins: joins, ByUser: byUser, Activity: -1, Reach: -1}
	if kind, chat, ok := store.ParseSource(source); ok {
		switch kind {
		case publisherv1.KindChannel:
			if in.Samples, err = s.store.Samples(ctx, chat, since); err != nil {
				return trust.Result{}, s.storeErr("samples", err)
			}
		case publisherv1.KindGroup:
			if r, err := s.store.LatestReport(ctx, chat); err == nil {
				in.Activity = r.Score
			}
		}
	}
	return trust.Assess(in), nil
}

// ScoreSources runs the daily verification: every source gets one score a
// day, kept with its reasons, and a chat's quality multiplier q moves one
// step toward what the score deserves. A chat whose label is suspicious or
// worse stops getting posts and has its payouts held. Safe to run any number
// of times a day.
func (s *Service) ScoreSources(ctx context.Context) error {
	now := s.now()
	day := dayKey(now)
	s.sweepAdvertiserChats(ctx)
	chats, err := s.store.ChatsInStates(ctx, store.ChatMeasuring, store.ChatActive, store.ChatSuspicious)
	if err != nil {
		return s.storeErr("chats", err)
	}
	for _, c := range chats {
		if err := s.scoreChat(ctx, c, day, now); err != nil {
			s.log.Error("chat not scored", "chat", c.ID, "err", err)
		}
	}
	ids, err := s.store.InstanceIDs(ctx)
	if err != nil {
		return s.storeErr("instances", err)
	}
	for _, id := range ids {
		if err := s.scoreBot(ctx, id, day, now); err != nil {
			s.log.Error("bot not scored", "instance", id, "err", err)
		}
	}
	return s.activateGroups(ctx, now)
}

func (s *Service) scoreBot(ctx context.Context, id, day string, now time.Time) error {
	if done, err := s.store.HasScoreDay(ctx, id, day); err != nil || done {
		return s.wrapErr("score day", err)
	}
	res, err := s.assess(ctx, id, now)
	if err != nil {
		return err
	}
	q, _, err := s.store.BotQuality(ctx, id)
	if err != nil {
		return s.storeErr("bot quality", err)
	}
	if res.Judged {
		q = trust.NextQ(q, res.Score)
	}
	blocked := res.Judged && trust.Blocked(res.Label)
	if err := s.store.SetBotQuality(ctx, id, q, blocked); err != nil {
		return s.storeErr("set bot quality", err)
	}
	_, err = s.store.SaveScoreDay(ctx, store.ScoreRow{Source: id, Day: day, Score: res.Score, Label: res.Label, Q: q, Reasons: res.Reasons})
	return s.wrapErr("save score", err)
}

func (s *Service) wrapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	return s.storeErr(op, err)
}

// nextState is the state a chat is in after today's score: an active chat
// whose label is suspicious or worse stops getting posts; a suspicious one
// that recovers returns (a group only past the operator's line).
func nextState(c store.PubChat, res trust.Result, st store.Settings) string {
	blocked := res.Judged && trust.Blocked(res.Label)
	switch {
	case c.State == store.ChatActive && blocked:
		return store.ChatSuspicious
	case c.State == store.ChatSuspicious && res.Judged && !blocked && (c.Kind == publisherv1.KindChannel || res.Score >= st.MinGroupScore()):
		return store.ChatActive
	}
	return c.State
}

// chatPatch is what today's score changes about a chat. Q moves only for a
// chat that is live (not still being measured) and judged.
func (s *Service) chatPatch(ctx context.Context, c store.PubChat, res trust.Result, st store.Settings, now time.Time) (store.ChatPatch, error) {
	q := c.Q
	if c.State != store.ChatMeasuring && res.Judged {
		q = trust.NextQ(c.Q, res.Score)
	}
	state := nextState(c, res, st)
	patch := store.ChatPatch{Score: &res.Score, Q: &q, ScoredAt: &now, State: &state}
	if c.Kind == publisherv1.KindGroup && state != store.ChatMeasuring {
		tier, err := s.tierFor(ctx, res.Score)
		if err != nil {
			return patch, err
		}
		patch.Tier = &tier
	}
	return patch, nil
}

func (s *Service) scoreChat(ctx context.Context, c store.PubChat, day string, now time.Time) error {
	source := c.Source()
	if done, err := s.store.HasScoreDay(ctx, source, day); err != nil || done {
		return s.wrapErr("score day", err)
	}
	res, err := s.assess(ctx, source, now)
	if err != nil {
		return err
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return s.storeErr("settings", err)
	}
	patch, err := s.chatPatch(ctx, c, res, st, now)
	if err != nil {
		return err
	}
	if _, err := s.store.PatchChat(ctx, c.ID, patch); err != nil {
		return s.storeErr("patch chat", err)
	}
	row := store.ScoreRow{Source: source, Day: day, Score: res.Score, Label: res.Label, Q: *patch.Q, Reasons: res.Reasons}
	if _, err := s.store.SaveScoreDay(ctx, row); err != nil {
		return s.storeErr("save score", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditScore, Chat: c.ID, User: c.Owner, Source: source,
		Detail: fmt.Sprintf("score %d (%s), q %.4f → %.4f, state %s → %s", res.Score, res.Label, c.Q, *patch.Q, c.State, *patch.State)})
	return nil
}

// tierFor is the best tier a score reaches, "" when it reaches none.
func (s *Service) tierFor(ctx context.Context, score int) (string, error) {
	tiers, err := s.store.GroupTiers(ctx)
	if err != nil {
		return "", s.storeErr("tiers", err)
	}
	best := ""
	for _, t := range tiers {
		if score >= t.MinScore {
			best = t.Key
		}
	}
	return best, nil
}

// measuredLongEnough reports whether a group has been watched for MeasureDays
// and has a score and a report to decide on.
func (s *Service) measuredLongEnough(ctx context.Context, c store.PubChat, now time.Time) bool {
	if c.Kind != publisherv1.KindGroup || c.MeasuringSince.IsZero() || c.ScoredAt.IsZero() || now.Before(c.MeasuringSince.AddDate(0, 0, MeasureDays)) {
		return false
	}
	_, err := s.store.LatestReport(ctx, c.ID)
	return err == nil
}

// activateGroups moves a group that has been measured for MeasureDays to
// active when its score reaches the operator's line. A group below the line
// stays measuring (or suspicious, when its label says so).
func (s *Service) activateGroups(ctx context.Context, now time.Time) error {
	st, err := s.store.Settings(ctx)
	if err != nil {
		return s.storeErr("settings", err)
	}
	chats, err := s.store.ChatsInStates(ctx, store.ChatMeasuring)
	if err != nil {
		return s.storeErr("chats", err)
	}
	for _, c := range chats {
		if !s.measuredLongEnough(ctx, c, now) {
			continue
		}
		if err := s.decideMeasured(ctx, c, st); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) decideMeasured(ctx context.Context, c store.PubChat, st store.Settings) error {
	switch {
	case c.Score >= st.MinGroupScore():
		tier, err := s.tierFor(ctx, c.Score)
		if err != nil {
			return err
		}
		q := trust.StartQ(trust.KindGroup)
		if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{State: ptr(store.ChatActive), Q: &q, Tier: &tier}); err != nil {
			return s.storeErr("activate", err)
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Chat: c.ID, User: c.Owner, Source: c.Source(),
			Detail: fmt.Sprintf("measured %d days, score %d ≥ %d: active, tier %q, q %.1f", MeasureDays, c.Score, st.MinGroupScore(), tier, q)})
	case trust.Blocked(trust.Label(c.Score)):
		if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{State: ptr(store.ChatSuspicious)}); err != nil {
			return s.storeErr("suspicious", err)
		}
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Chat: c.ID, User: c.Owner, Source: c.Source(), Detail: fmt.Sprintf("measured, score %d: suspicious", c.Score)})
	}
	return nil
}
