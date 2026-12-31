package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	_ "time/tzdata" // the Tehran zone must exist on an image without zoneinfo

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// Channel and group publishers (spec PUBLISHERS-SPEC §4): the events the bots
// report, the daily verification of every source, and the scheduler that
// puts a campaign's ad into a chat and takes it out again.

// MeasureDays is how long a group is watched silently before it may become active.
const MeasureDays = 7

// scoreWindow is how far back a source's joins are looked at.
const scoreWindow = 30 * 24 * time.Hour

// Audit kinds that are the service's own, beside adsv1's.
const (
	AuditIgnoredAdvertiserChannel = "ignored_advertiser_channel"
	AuditIgnoredChat              = "ignored_chat"
)

const actorService = "service"

var tehran = loadTehran() //nolint:gochecknoglobals // read-only after init; loading the zone per call would hit the disk each time

func loadTehran() *time.Location {
	if l, err := time.LoadLocation("Asia/Tehran"); err == nil {
		return l
	}
	return time.FixedZone("IRST", 3*3600+1800)
}

// SetPublisher wires the bots' client. Call before serving; without it the
// scheduler does nothing.
func (s *Service) SetPublisher(p clients.Publisher) { s.pub = p }

func (s *Service) audit(ctx context.Context, a store.AuditRow) {
	if a.At.IsZero() {
		a.At = s.now()
	}
	if a.Actor == "" {
		a.Actor = actorService
	}
	if err := s.store.AddAudit(ctx, a); err != nil {
		s.log.Error("audit line not written", "kind", a.Kind, "err", err)
	}
}

func dayKey(t time.Time) string { return t.UTC().Format("2006-01-02") }

func sourceKindOf(source string) string {
	if k, _, ok := store.ParseSource(source); ok {
		return k
	}
	return trust.KindBot
}

// ownerParty is the wallet party a chat's earnings go to.
func ownerParty(owner int64) string { return "user:" + strconv.FormatInt(owner, 10) }

func windowsOpen(ws []linkv1.Window, now time.Time) bool {
	if len(ws) == 0 {
		return true
	}
	local := now.In(tehran)
	minute := local.Hour()*60 + local.Minute()
	for _, w := range ws {
		day := local.Weekday()
		has := func(d time.Weekday) bool { return w.Days&(1<<d) != 0 }
		switch {
		case w.From == w.To:
			if has(day) {
				return true
			}
		case w.From < w.To:
			if has(day) && minute >= w.From && minute < w.To {
				return true
			}
		default:
			if has(day) && minute >= w.From || has((day+6)%7) && minute < w.To {
				return true
			}
		}
	}
	return false
}

// ── events from the bots ───────────────────────────────────────────────────

func botOf(c store.PubChat, kind, bot string) bool { return c.Bot == publisherv1.JoinBot(kind, bot) }

// ChatSeen handles a bot being added to, removed from or re-righted in a chat.
//
// Only the right kind of bot may report a kind of chat: a channel is accepted
// from a pool member-bot alone, a group from the group watcher alone. A
// channel that is the target of any campaign belongs to an advertiser (the
// member-bot was added to count joins) and never becomes a publisher.
func (s *Service) ChatSeen(ctx context.Context, e publisherv1.ChatSeen) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	if err := s.rightBot(e); err != nil {
		return err
	}
	cur, err := s.store.PublisherChat(ctx, e.ChatID)
	known := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return s.storeErr("chat", err)
	}
	if e.Change == publisherv1.SeenRemoved {
		return s.chatRemoved(ctx, cur, known, e)
	}
	if ignored, err := s.ignoreAdvertiserChannel(ctx, e, cur, known); err != nil || ignored {
		return err
	}
	if err := s.checkSize(ctx, e, known); err != nil {
		return err
	}
	return s.registerSeen(ctx, e, cur, known)
}

// rightBot refuses a report from the wrong kind of bot for the chat's kind.
func (s *Service) rightBot(e publisherv1.ChatSeen) error {
	want := publisherv1.BotMember
	if e.Kind == publisherv1.KindGroup {
		want = publisherv1.BotGroup
	}
	if e.BotKind == want {
		return nil
	}
	s.log.Warn("chat report from the wrong kind of bot ignored", "chat", e.ChatID, "kind", e.Kind, "bot_kind", e.BotKind)
	return fault(CodePermissionDenied, "a %s is not reported by a %s bot", e.Kind, e.BotKind)
}

// ignoreAdvertiserChannel handles a chat that is a campaign's target: it is
// never a publisher, and one already registered is disabled.
func (s *Service) ignoreAdvertiserChannel(ctx context.Context, e publisherv1.ChatSeen, cur store.PubChat, known bool) (bool, error) {
	targets, err := s.store.CampaignTargetsChat(ctx, e.ChatID)
	if err != nil {
		return false, s.storeErr("campaign chat", err)
	}
	if !targets {
		return false, nil
	}
	if known {
		s.disableAsAdvertiser(ctx, cur)
	}
	s.log.Info("advertiser channel is not a publisher", "chat", e.ChatID)
	s.audit(ctx, store.AuditRow{Kind: AuditIgnoredAdvertiserChannel, Chat: e.ChatID, Source: store.SourceOf(e.Kind, e.ChatID),
		Detail: "bot " + publisherv1.JoinBot(e.BotKind, e.Bot) + " is in a chat that is a campaign target"})
	return true, nil
}

// checkSize refuses a new chat under the minimum for its kind.
func (s *Service) checkSize(ctx context.Context, e publisherv1.ChatSeen, known bool) error {
	minMembers := publisherv1.MinChannelMembers
	if e.Kind == publisherv1.KindGroup {
		minMembers = publisherv1.MinGroupMembers
	}
	if known || e.Members >= minMembers {
		return nil
	}
	s.audit(ctx, store.AuditRow{Kind: AuditIgnoredChat, Chat: e.ChatID, Detail: fmt.Sprintf("%d members, the minimum is %d", e.Members, minMembers)})
	return fault(CodeFailedPrecondition, "a %s needs at least %d members", e.Kind, minMembers)
}

// registerSeen stores what the bot sees. A new chat starts in review (a
// channel) or measuring (a group); an existing one keeps its state, owner and
// the operator's fields.
func (s *Service) registerSeen(ctx context.Context, e publisherv1.ChatSeen, cur store.PubChat, known bool) error {
	in := store.SeenChat{ID: e.ChatID, Kind: e.Kind, Title: e.Title, Username: e.Username, Members: e.Members,
		Bot: publisherv1.JoinBot(e.BotKind, e.Bot), CanPost: e.CanPost, CanDelete: e.CanDelete, At: e.At, Owner: e.AddedBy}
	if known {
		// Whoever added the bot first stays the owner; the rest is the stored row's.
		in.Owner, in.State, in.Q, in.DailyCap = cur.Owner, cur.State, cur.Q, cur.DailyCap
	} else if err := s.newChatDefaults(ctx, &in); err != nil {
		return err
	}
	c, created, err := s.store.SaveSeen(ctx, in)
	if err != nil {
		return s.storeErr("save chat", err)
	}
	switch {
	case created:
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Chat: c.ID, User: c.Owner, Source: c.Source(), Actor: ownerParty(c.Owner),
			Detail: fmt.Sprintf("registered as %s with %d members, state %s", c.Kind, c.Members, c.State)})
	case c.State == store.ChatDisabled && !cur.CanPost && e.CanPost && e.Change == publisherv1.SeenAdded:
		// The bot was removed (which disabled the chat) and is back: begin again.
		s.reenter(ctx, c, e.At)
	}
	return nil
}

// newChatDefaults sets the state, quality and cap a new chat starts with.
func (s *Service) newChatDefaults(ctx context.Context, in *store.SeenChat) error {
	if in.Owner <= 0 {
		return fault(CodeInvalidArgument, "who added the bot is required for a new chat")
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return s.storeErr("settings", err)
	}
	in.State, in.Q, in.DailyCap = store.ChatReview, trust.StartQ(trust.KindChannel), st.DailyCap()
	if in.Kind == publisherv1.KindGroup {
		in.State, in.Q = store.ChatMeasuring, trust.StartQ(trust.KindGroup)
	}
	return nil
}

func (s *Service) reenter(ctx context.Context, c store.PubChat, at time.Time) {
	if c.Kind == publisherv1.KindGroup {
		if err := s.store.ResetMeasuring(ctx, c.ID, at); err != nil {
			s.log.Error("group not measuring again", "chat", c.ID, "err", err)
			return
		}
	} else if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{State: ptr(store.ChatReview)}); err != nil {
		s.log.Error("channel not in review again", "chat", c.ID, "err", err)
		return
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Chat: c.ID, User: c.Owner, Source: c.Source(), Detail: "bot is back; begins again"})
}

func (s *Service) chatRemoved(ctx context.Context, c store.PubChat, known bool, e publisherv1.ChatSeen) error {
	if !known || !botOf(c, e.BotKind, e.Bot) {
		return nil
	}
	patch := store.ChatPatch{CanPost: ptr(false), CanDelete: ptr(false)}
	if c.State != store.ChatBanned {
		patch.State = ptr(store.ChatDisabled)
	}
	if _, err := s.store.PatchChat(ctx, c.ID, patch); err != nil {
		return s.storeErr("chat removed", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Chat: c.ID, User: c.Owner, Source: c.Source(), Detail: "bot removed from the chat; disabled"})
	return nil
}

// disableAsAdvertiser takes a registered publisher out of service when its
// chat turns out to be a campaign's target: a channel cannot be both.
func (s *Service) disableAsAdvertiser(ctx context.Context, c store.PubChat) {
	if c.State == store.ChatDisabled || c.State == store.ChatBanned {
		return
	}
	if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{State: ptr(store.ChatDisabled)}); err != nil {
		s.log.Error("advertiser chat not disabled as publisher", "chat", c.ID, "err", err)
		return
	}
	s.audit(ctx, store.AuditRow{Kind: AuditIgnoredAdvertiserChannel, Chat: c.ID, User: c.Owner, Source: c.Source(), Detail: "chat became a campaign target; disabled as publisher"})
}

// sweepAdvertiserChats disables every registered publisher whose chat is now a campaign target.
func (s *Service) sweepAdvertiserChats(ctx context.Context) {
	chats, err := s.store.ChatsInStates(ctx, store.ChatMeasuring, store.ChatReview, store.ChatActive, store.ChatSuspicious)
	if err != nil {
		s.log.Warn("publisher chats unreadable", "err", err)
		return
	}
	for _, c := range chats {
		if targets, err := s.store.CampaignTargetsChat(ctx, c.ID); err == nil && targets {
			s.disableAsAdvertiser(ctx, c)
		}
	}
}

// ChatMembers handles a member-count sample.
func (s *Service) ChatMembers(ctx context.Context, e publisherv1.ChatMembers) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, e.ChatID)
	if err != nil {
		return s.storeErr("chat", err)
	}
	if !botOf(c, e.BotKind, e.Bot) {
		return fault(CodePermissionDenied, "sample from a bot that does not serve chat %d", e.ChatID)
	}
	if err := s.store.AddSample(ctx, c.ID, e.At, e.Members); err != nil {
		return s.storeErr("sample", err)
	}
	if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{Members: &e.Members}); err != nil {
		return s.storeErr("members", err)
	}
	return nil
}

// GroupActivity keeps the group watcher's daily report: one factor of the group's score.
func (s *Service) GroupActivity(ctx context.Context, r publisherv1.GroupActivity) error {
	if err := r.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, r.ChatID)
	if err != nil {
		return s.storeErr("chat", err)
	}
	if c.Kind != publisherv1.KindGroup || c.Bot != publisherv1.JoinBot(publisherv1.BotGroup, r.Bot) {
		return fault(CodePermissionDenied, "report from a bot that does not watch group %d", r.ChatID)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return fault(CodeInternal, "report: %v", err)
	}
	if err := s.store.SaveReport(ctx, c.ID, r.Day, r.Score, raw); err != nil {
		return s.storeErr("report", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditScore, Chat: c.ID, Source: c.Source(), Detail: fmt.Sprintf("activity report %s: score %d, reasons %v", r.Day, r.Score, r.Reasons)})
	return nil
}

// PostDone handles a bot saying an ad appeared in, or left, a chat.
func (s *Service) PostDone(ctx context.Context, e publisherv1.PostDone) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, e.ChatID)
	if err != nil {
		return s.storeErr("chat", err)
	}
	if !botOf(c, e.BotKind, e.Bot) {
		return fault(CodePermissionDenied, "post report from a bot that does not serve chat %d", e.ChatID)
	}
	p, err := s.store.Post(ctx, e.Campaign, e.ChatID)
	if err != nil {
		return s.storeErr("post", err)
	}
	if e.Removed {
		if p.State == store.PostRemoved {
			return nil
		}
		return s.finishPost(ctx, p, c, store.PostRemoved, e.Reason, e.At, false)
	}
	switch p.State {
	case store.PostPending, store.PostAsking:
		return s.markPosted(ctx, p, c, e.MessageID, e.At)
	case store.PostPosted:
		if _, err := s.store.UpdatePost(ctx, p.ID, store.PostUpdate{MessageID: e.MessageID, PostedAt: e.At}); err != nil {
			return s.storeErr("post", err)
		}
	}
	return nil
}

func (s *Service) markPosted(ctx context.Context, p store.PubPost, c store.PubChat, msg int, at time.Time) error {
	if _, err := s.store.UpdatePost(ctx, p.ID, store.PostUpdate{State: store.PostPosted, MessageID: msg, PostedAt: at}); err != nil {
		return s.storeErr("post", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditPost, Campaign: p.Campaign, Chat: c.ID, Source: c.Source(), At: at, Detail: fmt.Sprintf("message %d, up until %s", msg, p.ExpiresAt.Format(time.RFC3339))})
	return nil
}

// AskAnswer handles the owner's decision on a manual-approval post.
func (s *Service) AskAnswer(ctx context.Context, e publisherv1.AskAnswer) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	p, err := s.store.PostByAsk(ctx, e.AskID)
	if err != nil {
		return s.storeErr("ask", err)
	}
	c, err := s.store.PublisherChat(ctx, p.ChatID)
	if err != nil {
		return s.storeErr("chat", err)
	}
	if !botOf(c, e.BotKind, e.Bot) || (e.Owner != 0 && e.Owner != c.Owner) {
		return fault(CodePermissionDenied, "answer from someone who is not this chat's owner or bot")
	}
	if p.State != store.PostAsking {
		return nil // late or repeated
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditAnswer, Campaign: p.Campaign, Chat: c.ID, User: c.Owner, Source: c.Source(), Actor: ownerParty(c.Owner), Detail: e.Answer, At: e.At})
	if e.Answer == publisherv1.AnswerYes {
		camp, err := s.store.Campaign(ctx, p.Campaign)
		if err != nil {
			return s.storeErr("campaign", err)
		}
		return s.doPost(ctx, p, camp, c)
	}
	reason := "owner_declined"
	if e.Answer == publisherv1.AnswerExpired {
		reason = "ask_expired"
	}
	return s.finishPost(ctx, p, c, store.PostSkipped, reason, s.now(), true)
}

// Join handles a person joining or leaving an advertiser's chat through a
// link: a publisher's, or a bot's.
func (s *Service) Join(ctx context.Context, e publisherv1.Join) error {
	if err := e.Validate(); err != nil {
		return fault(CodeInvalidArgument, "%v", err)
	}
	// A report from before the loss was noticed shows that an estimated gap
	// was dated too early; the report may have waited in the member-bot.
	if err := s.store.ProvenSeen(ctx, e.AdvertiserChat, e.At); err != nil {
		return s.storeErr("gap", err)
	}
	if gap, err := s.store.InGap(ctx, e.AdvertiserChat, e.At); err != nil || gap {
		if err != nil {
			return s.storeErr("gap", err)
		}
		return nil // nothing is counted while the chat could not be seen
	}
	if publisherv1.IsBotLink(e.Link) {
		return s.botJoin(ctx, e)
	}
	if publisherv1.IsSharedLink(e.Link) || e.LinkURL != "" {
		return s.sharedJoin(ctx, e)
	}
	c, camp, p, err := s.joinContext(ctx, e)
	if err != nil {
		return err
	}
	if e.Left {
		return s.recordLeave(ctx, e, c, camp)
	}
	j := store.PubJoin{Source: c.Source(), Chat: e.AdvertiserChat, User: e.User, At: e.At, PostedAt: p.PostedAt, Link: e.Link, Via: viaOf(c),
		Thin: e.IsBot || (!e.HasUsername && !e.IsPremium)}
	return s.countJoin(ctx, e, j, camp.ID, c.ID, joinDetail(e, p))
}

// joinContext loads what a join event refers to and checks it hangs together.
func (s *Service) joinContext(ctx context.Context, e publisherv1.Join) (store.PubChat, store.Campaign, store.PubPost, error) {
	c, err := s.store.PublisherChat(ctx, e.Chat)
	if err != nil {
		return c, store.Campaign{}, store.PubPost{}, s.storeErr("chat", err)
	}
	camp, err := s.store.Campaign(ctx, e.Campaign)
	if err != nil {
		return c, camp, store.PubPost{}, s.storeErr("campaign", err)
	}
	if camp.ChatID != e.AdvertiserChat || camp.Kind != store.KindJoin {
		return c, camp, store.PubPost{}, fault(CodeInvalidArgument, "campaign %d is not about chat %d", e.Campaign, e.AdvertiserChat)
	}
	p, err := s.store.Post(ctx, e.Campaign, e.Chat)
	if err != nil {
		return c, camp, p, s.storeErr("post", err)
	}
	return c, camp, p, nil
}

func viaOf(c store.PubChat) string {
	if c.Kind == publisherv1.KindGroup {
		return "grp"
	}
	return "chan"
}

func (s *Service) recordLeave(ctx context.Context, e publisherv1.Join, c store.PubChat, camp store.Campaign) error {
	ok, err := s.store.RecordLeave(ctx, e.AdvertiserChat, e.User, e.At, "")
	if err != nil {
		return s.storeErr("leave", err)
	}
	if ok {
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditLeave, Campaign: camp.ID, Chat: c.ID, User: e.User, Source: c.Source(), At: e.At,
			Detail: "left " + strconv.FormatInt(e.AdvertiserChat, 10)})
	}
	return nil
}

// joinVoid is why a join pays nobody from the start, "" when it may pay.
func (s *Service) joinVoid(ctx context.Context, e publisherv1.Join) (string, error) {
	banned, err := s.store.Banned(ctx, adsv1.BanUser, e.User)
	switch {
	case err != nil:
		return "", s.storeErr("ban", err)
	case banned:
		return "user_banned", nil
	case e.IsBot:
		return "bot_account", nil
	}
	return "", nil
}

func joinDetail(e publisherv1.Join, p store.PubPost) string {
	detail := "joined " + strconv.FormatInt(e.AdvertiserChat, 10)
	if d, ok := (trust.Obs{PostedAt: p.PostedAt, ClickedAt: e.At}).Delay(); ok {
		detail += fmt.Sprintf(", %ds after the post", int64(d.Seconds()))
	}
	return detail
}

// judgeJoiner scores the person now that this join is recorded; a suspicious
// user's join pays nobody.
func (s *Service) judgeJoiner(ctx context.Context, user int64, source string, chat, campaign, pubChat int64) error {
	score, _, err := s.userScore(ctx, user)
	if err != nil {
		return err
	}
	if !trust.Blocked(trust.Label(score)) {
		return nil
	}
	if err := s.store.VoidRow(ctx, source, chat, user, "user_suspicious"); err != nil {
		return s.storeErr("void", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditVoid, Campaign: campaign, Chat: pubChat, User: user, Source: source, Detail: fmt.Sprintf("user_suspicious, score %d", score)})
	return nil
}

// userScore is a person's platform-wide score.
func (s *Service) userScore(ctx context.Context, user int64) (int, []trust.Reason, error) {
	now := s.now()
	obs, err := s.store.UserObs(ctx, []int64{user}, now.Add(-scoreWindow))
	if err != nil {
		return 0, nil, s.storeErr("user observations", err)
	}
	short, err := s.store.UserShortStays(ctx, user)
	if err != nil {
		return 0, nil, s.storeErr("short stays", err)
	}
	banned, err := s.store.Banned(ctx, adsv1.BanUser, user)
	if err != nil {
		return 0, nil, s.storeErr("ban", err)
	}
	score, reasons := trust.UserScore(trust.UserInput{Obs: obs[user], ShortStays: short, Banned: banned})
	return score, reasons, nil
}

func ptr[T any](v T) *T { return &v }

func unmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }
