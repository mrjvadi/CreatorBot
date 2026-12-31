package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/store"
	"github.com/mrjvadi/ads/internal/trust"
)

// The operator's and chat owners' surface for publishers and verification
// (contracts adsv1/publishers.go). Operator subjects need an operator caller;
// owner subjects scope by the user the panel names and never show a score.

func chatView(c store.PubChat) publisherv1.Chat {
	return publisherv1.Chat{ID: c.ID, Kind: c.Kind, Title: c.Title, Username: c.Username, Owner: c.Owner, Members: c.Members, State: c.State,
		Rate: publisherv1.Money{Asset: c.RateAsset, Minor: c.RateMinor}, Tier: c.Tier, Score: c.Score, Q: c.Q,
		Approval: c.Approval, Windows: c.Windows, DailyCap: c.DailyCap, Bot: c.Bot}
}

func reasonViews(rs []trust.Reason) []adsv1.Reason {
	out := make([]adsv1.Reason, 0, len(rs))
	for _, r := range rs {
		out = append(out, adsv1.Reason{Key: r.Key, Value: r.Value, Points: r.Points})
	}
	return out
}

func scoreDays(rows []store.ScoreRow) []adsv1.ScoreDay {
	out := make([]adsv1.ScoreDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, adsv1.ScoreDay{Day: r.Day, Score: r.Score, Label: r.Label, Q: r.Q})
	}
	return out
}

func cursorID(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// PublisherChats answers svc.v1.ads.publisher.chats.
func (s *Service) PublisherChats(ctx context.Context, req adsv1.PublisherListRequest) (adsv1.PublisherChatList, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.PublisherChatList{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.PublisherChatList{}, fault(CodeInvalidArgument, "%v", err)
	}
	limit := req.Limit
	if limit == 0 {
		limit = 50
	}
	chats, total, err := s.store.PublisherChats(ctx, store.ChatFilter{Kind: req.Kind, State: req.State, Query: req.Query, After: cursorID(req.Cursor), Limit: limit})
	if err != nil {
		return adsv1.PublisherChatList{}, s.storeErr("chats", err)
	}
	out := adsv1.PublisherChatList{Items: make([]adsv1.PublisherChatRow, 0, len(chats)), Total: total}
	for _, c := range chats {
		t, err := s.store.Totals(ctx, c.Source(), c.ID)
		if err != nil {
			return adsv1.PublisherChatList{}, s.storeErr("totals", err)
		}
		hist, err := s.store.ScoreHistory(ctx, c.Source(), 14)
		if err != nil {
			return adsv1.PublisherChatList{}, s.storeErr("history", err)
		}
		row := adsv1.PublisherChatRow{Chat: chatView(c), Earned: money(c.RateAsset, t.EarnedMinor), Joins: t.Joins}
		for _, h := range hist {
			row.QTrend = append(row.QTrend, h.Q)
		}
		out.Items = append(out.Items, row)
	}
	if len(chats) == limit {
		out.Next = strconv.FormatInt(chats[len(chats)-1].ID, 10)
	}
	return out, nil
}

// PublisherChat answers svc.v1.ads.publisher.chat.
func (s *Service) PublisherChat(ctx context.Context, req adsv1.PublisherChatRequest) (adsv1.PublisherChatDetail, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.PublisherChatDetail{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.PublisherChatDetail{}, fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, req.ChatID)
	if err != nil {
		return adsv1.PublisherChatDetail{}, s.storeErr("chat", err)
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.PublisherChatDetail{}, s.storeErr("settings", err)
	}
	t, err := s.store.Totals(ctx, c.Source(), c.ID)
	if err != nil {
		return adsv1.PublisherChatDetail{}, s.storeErr("totals", err)
	}
	accrued, err := s.pendingFor(ctx, c.Source(), st.Policy())
	if err != nil {
		return adsv1.PublisherChatDetail{}, err
	}
	hist, err := s.store.ScoreHistory(ctx, c.Source(), 30)
	if err != nil {
		return adsv1.PublisherChatDetail{}, s.storeErr("history", err)
	}
	out := adsv1.PublisherChatDetail{Chat: chatView(c), Earned: money(st.Asset, t.EarnedMinor), Pending: money(st.Asset, t.HeldMinor+accrued),
		Posts: t.Posts, Joins: t.Joins, Voided: t.Voided, History: scoreDays(hist)}
	if r, err := s.store.LatestReport(ctx, c.ID); err == nil {
		var rep publisherv1.GroupActivity
		if jsonErr := unmarshal(r.Raw, &rep); jsonErr == nil {
			out.LastReport = &rep
		}
	}
	return out, nil
}

// PublisherDecide answers svc.v1.ads.publisher.review: approve a channel with a rate, or reject it.
func (s *Service) PublisherDecide(ctx context.Context, req adsv1.PublisherDecide) (publisherv1.Chat, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return publisherv1.Chat{}, err
	}
	if err := req.Validate(); err != nil {
		return publisherv1.Chat{}, fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, req.ChatID)
	if err != nil {
		return publisherv1.Chat{}, s.storeErr("chat", err)
	}
	if c.State != store.ChatReview {
		return publisherv1.Chat{}, Fault{Code: CodeFailedPrecondition, Reason: ReasonNotPending, Message: "chat is " + c.State + ", not in review"}
	}
	patch := store.ChatPatch{State: ptr(store.ChatDisabled)}
	detail := "rejected"
	if req.Approve {
		st, err := s.store.Settings(ctx)
		if err != nil {
			return publisherv1.Chat{}, s.storeErr("settings", err)
		}
		if req.Rate.Asset != st.Asset {
			return publisherv1.Chat{}, fault(CodeInvalidArgument, "rates are in %s", st.Asset)
		}
		q := trust.StartQChannel
		patch = store.ChatPatch{State: ptr(store.ChatActive), RateMinor: &req.Rate.Minor, RateAsset: &req.Rate.Asset, Q: &q}
		detail = fmt.Sprintf("approved at %d %s per 1000 joins", req.Rate.Minor, req.Rate.Asset)
	}
	if note := strings.TrimSpace(req.Note); note != "" {
		detail += ": " + note
	}
	out, err := s.store.PatchChat(ctx, c.ID, patch)
	if err != nil {
		return publisherv1.Chat{}, s.storeErr("decide", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Actor: req.By, Chat: c.ID, User: c.Owner, Source: c.Source(), Detail: detail})
	if req.Approve {
		minor := req.Rate.Minor
		s.audit(ctx, store.AuditRow{Kind: adsv1.AuditRate, Actor: req.By, Chat: c.ID, User: c.Owner, Source: c.Source(), Minor: &minor, Asset: req.Rate.Asset, Detail: "rate set at review"})
	}
	return chatView(out), nil
}

// PublisherUpdate answers svc.v1.ads.publisher.chat.update.
func (s *Service) PublisherUpdate(ctx context.Context, req adsv1.PublisherUpdate) (publisherv1.Chat, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return publisherv1.Chat{}, err
	}
	if err := req.Validate(); err != nil {
		return publisherv1.Chat{}, fault(CodeInvalidArgument, "%v", err)
	}
	c, err := s.store.PublisherChat(ctx, req.ChatID)
	if err != nil {
		return publisherv1.Chat{}, s.storeErr("chat", err)
	}
	edit := chatEdit{patch: store.ChatPatch{DailyCap: req.DailyCap}}
	for _, step := range []func(context.Context, store.PubChat, adsv1.PublisherUpdate, *chatEdit) error{s.editRate, s.editTier, s.editEnabled} {
		if err := step(ctx, c, req, &edit); err != nil {
			return publisherv1.Chat{}, err
		}
	}
	out, err := s.store.PatchChat(ctx, c.ID, edit.patch)
	if err != nil {
		return publisherv1.Chat{}, s.storeErr("update chat", err)
	}
	for _, l := range edit.lines {
		l.Actor, l.Chat, l.User, l.Source = req.By, c.ID, c.Owner, c.Source()
		s.audit(ctx, l)
	}
	return chatView(out), nil
}

// chatEdit is an operator's update being assembled: the patch and the audit lines it earns.
type chatEdit struct {
	patch store.ChatPatch
	lines []store.AuditRow
}

func (s *Service) editRate(ctx context.Context, c store.PubChat, req adsv1.PublisherUpdate, e *chatEdit) error {
	if req.Rate == nil {
		return nil
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return s.storeErr("settings", err)
	}
	if req.Rate.Asset != st.Asset {
		return fault(CodeInvalidArgument, "rates are in %s", st.Asset)
	}
	e.patch.RateMinor, e.patch.RateAsset = &req.Rate.Minor, &req.Rate.Asset
	minor := req.Rate.Minor
	e.lines = append(e.lines, store.AuditRow{Kind: adsv1.AuditRate, Minor: &minor, Asset: req.Rate.Asset, Detail: fmt.Sprintf("rate %d → %d", c.RateMinor, req.Rate.Minor)})
	return nil
}

func (s *Service) editTier(ctx context.Context, c store.PubChat, req adsv1.PublisherUpdate, e *chatEdit) error {
	if req.Tier == nil {
		return nil
	}
	if *req.Tier != "" {
		if err := s.tierExists(ctx, *req.Tier); err != nil {
			return err
		}
	}
	e.patch.Tier = req.Tier
	e.lines = append(e.lines, store.AuditRow{Kind: adsv1.AuditRate, Detail: fmt.Sprintf("tier %q → %q", c.Tier, *req.Tier)})
	return nil
}

func (s *Service) tierExists(ctx context.Context, key string) error {
	tiers, err := s.store.GroupTiers(ctx)
	if err != nil {
		return s.storeErr("tiers", err)
	}
	for _, t := range tiers {
		if t.Key == key {
			return nil
		}
	}
	return fault(CodeInvalidArgument, "no tier %q", key)
}

func (s *Service) editEnabled(_ context.Context, c store.PubChat, req adsv1.PublisherUpdate, e *chatEdit) error {
	if req.Enabled == nil {
		return nil
	}
	if c.State == store.ChatBanned {
		return Fault{Code: CodeFailedPrecondition, Reason: ReasonWrongState, Message: "a banned chat is unbanned first"}
	}
	state := store.ChatDisabled
	if *req.Enabled {
		state = store.ChatActive
	}
	e.patch.State = &state
	e.lines = append(e.lines, store.AuditRow{Kind: adsv1.AuditReview, Detail: fmt.Sprintf("state %s → %s", c.State, state)})
	return nil
}

func tierViews(ts []store.GroupTier) adsv1.GroupTierTable {
	out := adsv1.GroupTierTable{Tiers: make([]adsv1.GroupTier, 0, len(ts))}
	for _, t := range ts {
		out.Tiers = append(out.Tiers, adsv1.GroupTier{Key: t.Key, Title: t.Title, MinScore: t.MinScore, Rate: money(t.RateAsset, t.RateMinor)})
	}
	return out
}

// GroupTiers answers svc.v1.ads.publisher.tiers.
func (s *Service) GroupTiers(ctx context.Context, req adsv1.AdminRequest) (adsv1.GroupTierTable, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.GroupTierTable{}, err
	}
	ts, err := s.store.GroupTiers(ctx)
	if err != nil {
		return adsv1.GroupTierTable{}, s.storeErr("tiers", err)
	}
	return tierViews(ts), nil
}

// SaveGroupTiers answers svc.v1.ads.publisher.tiers.save. Groups are moved to
// the tier their score now reaches.
func (s *Service) SaveGroupTiers(ctx context.Context, req adsv1.SaveGroupTiers) (adsv1.GroupTierTable, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.GroupTierTable{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.GroupTierTable{}, fault(CodeInvalidArgument, "%v", err)
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.GroupTierTable{}, s.storeErr("settings", err)
	}
	var ts []store.GroupTier
	for _, t := range req.Table.Tiers {
		if t.Rate.Asset != st.Asset {
			return adsv1.GroupTierTable{}, fault(CodeInvalidArgument, "rates are in %s", st.Asset)
		}
		ts = append(ts, store.GroupTier{Key: t.Key, Title: t.Title, MinScore: t.MinScore, RateMinor: t.Rate.Minor, RateAsset: t.Rate.Asset})
	}
	if err := s.store.SaveGroupTiers(ctx, ts); err != nil {
		return adsv1.GroupTierTable{}, s.storeErr("save tiers", err)
	}
	groups, err := s.store.ChatsInStates(ctx, store.ChatActive, store.ChatSuspicious)
	if err != nil {
		return adsv1.GroupTierTable{}, s.storeErr("groups", err)
	}
	for _, g := range groups {
		if g.Kind != publisherv1.KindGroup {
			continue
		}
		tier, err := s.tierFor(ctx, g.Score)
		if err != nil {
			return adsv1.GroupTierTable{}, err
		}
		if tier != g.Tier {
			if _, err := s.store.PatchChat(ctx, g.ID, store.ChatPatch{Tier: &tier}); err != nil {
				return adsv1.GroupTierTable{}, s.storeErr("retier", err)
			}
		}
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditRate, Actor: operatorName(req.Caller), Detail: fmt.Sprintf("group tier table saved: %d tiers", len(ts))})
	return tierViews(ts), nil
}

func operatorName(c adsv1.Caller) string { return c.ServiceID }

func banView(b store.Ban) adsv1.Ban {
	return adsv1.Ban{Target: b.Target, ID: b.TargetID, By: b.By, Reason: b.Reason, At: b.At, Active: b.Active, LiftedBy: b.LiftedBy, LiftedAt: b.LiftedAt, Voided: b.Voided}
}

// Ban answers svc.v1.ads.ban. A banned user's unpaid rows are voided at once;
// a banned chat posts nothing more, and its unpaid rows are held for the
// operator or, with Void, voided.
func (s *Service) Ban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Ban{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Ban{}, fault(CodeInvalidArgument, "%v", err)
	}
	var chat store.PubChat
	if req.Target == adsv1.BanChat {
		c, err := s.store.PublisherChat(ctx, req.ID)
		if err != nil {
			return adsv1.Ban{}, s.storeErr("chat", err)
		}
		chat = c
	}
	b, created, err := s.store.AddBan(ctx, store.Ban{Target: req.Target, TargetID: req.ID, By: req.By, Reason: req.Reason, At: s.now()})
	if err != nil {
		return adsv1.Ban{}, s.storeErr("ban", err)
	}
	if !created {
		return banView(b), nil
	}
	row, voided, err := s.applyBan(ctx, req, chat)
	if err != nil {
		return adsv1.Ban{}, err
	}
	if err := s.store.SetBanVoided(ctx, b.ID, voided); err != nil {
		return adsv1.Ban{}, s.storeErr("ban voided", err)
	}
	b.Voided = voided
	s.audit(ctx, row)
	if voided > 0 {
		v := row
		v.Kind, v.Detail = adsv1.AuditVoid, fmt.Sprintf("%d unpaid rows voided by the ban", voided)
		s.audit(ctx, v)
	}
	return banView(b), nil
}

// applyBan does what a new ban means and returns its audit line and how many rows it voided.
func (s *Service) applyBan(ctx context.Context, req adsv1.BanRequest, chat store.PubChat) (store.AuditRow, int, error) {
	row := store.AuditRow{Kind: adsv1.AuditBan, Actor: req.By, Detail: req.Reason}
	if req.Target == adsv1.BanUser {
		row.User = req.ID
		n, err := s.store.VoidUser(ctx, req.ID, "user_banned")
		return row, n, s.wrapErr("void user", err)
	}
	row.Chat, row.User, row.Source = chat.ID, chat.Owner, chat.Source()
	if _, err := s.store.PatchChat(ctx, chat.ID, store.ChatPatch{State: ptr(store.ChatBanned)}); err != nil {
		return row, 0, s.storeErr("ban chat", err)
	}
	if !req.Void {
		return row, 0, nil
	}
	n, err := s.store.VoidSource(ctx, chat.Source(), "chat_banned")
	return row, n, s.wrapErr("void source", err)
}

// Unban answers svc.v1.ads.unban. Rows already voided stay voided; an
// unbanned chat comes back disabled, for the operator to enable.
func (s *Service) Unban(ctx context.Context, req adsv1.BanRequest) (adsv1.Ban, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.Ban{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.Ban{}, fault(CodeInvalidArgument, "%v", err)
	}
	b, err := s.store.LiftBan(ctx, req.Target, req.ID, req.By, s.now())
	if err != nil {
		return adsv1.Ban{}, s.storeErr("unban", err)
	}
	row := store.AuditRow{Kind: adsv1.AuditUnban, Actor: req.By, Detail: req.Reason}
	if req.Target == adsv1.BanUser {
		row.User = req.ID
	} else if c, err := s.store.PublisherChat(ctx, req.ID); err == nil {
		row.Chat, row.User, row.Source = c.ID, c.Owner, c.Source()
		if c.State == store.ChatBanned {
			if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{State: ptr(store.ChatDisabled)}); err != nil {
				return adsv1.Ban{}, s.storeErr("unban chat", err)
			}
		}
	}
	s.audit(ctx, row)
	return banView(b), nil
}

// Bans answers svc.v1.ads.bans.
func (s *Service) Bans(ctx context.Context, req adsv1.BansRequest) (adsv1.BanList, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.BanList{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.BanList{}, fault(CodeInvalidArgument, "%v", err)
	}
	limit := req.Limit
	if limit == 0 {
		limit = 50
	}
	bans, err := s.store.Bans(ctx, req.Target, req.Active, cursorID(req.Cursor), limit)
	if err != nil {
		return adsv1.BanList{}, s.storeErr("bans", err)
	}
	out := adsv1.BanList{Items: make([]adsv1.Ban, 0, len(bans))}
	for _, b := range bans {
		out.Items = append(out.Items, banView(b))
	}
	if len(bans) == limit {
		out.Next = strconv.FormatInt(bans[len(bans)-1].ID, 10)
	}
	return out, nil
}

func joinSamples(rows []store.JoinRow) []adsv1.JoinSample {
	out := make([]adsv1.JoinSample, 0, len(rows))
	for _, j := range rows {
		js := adsv1.JoinSample{User: j.User, Source: j.Source, Campaign: j.Campaign, PostedAt: j.PostedAt, ClickedAt: j.ClickedAt, Left: j.Left, VoidReason: j.VoidReason}
		if js.ClickedAt.IsZero() {
			js.ClickedAt = j.JoinedAt
		}
		if d, ok := (trust.Obs{PostedAt: j.PostedAt, ClickedAt: j.ClickedAt}).Delay(); ok {
			js.DelaySeconds = int64(d.Seconds())
		}
		out = append(out, js)
	}
	return out
}

// VerifySource answers svc.v1.ads.verify.source: the live score with its
// reasons, q and the history of days.
func (s *Service) VerifySource(ctx context.Context, req adsv1.VerifySourceRequest) (adsv1.SourceVerification, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.SourceVerification{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.SourceVerification{}, fault(CodeInvalidArgument, "%v", err)
	}
	days, recent := req.Days, req.Recent
	if days == 0 {
		days = 30
	}
	if recent == 0 {
		recent = 20
	}
	res, err := s.assess(ctx, req.Source, s.now())
	if err != nil {
		return adsv1.SourceVerification{}, err
	}
	hist, err := s.store.ScoreHistory(ctx, req.Source, days)
	if err != nil {
		return adsv1.SourceVerification{}, s.storeErr("history", err)
	}
	out := adsv1.SourceVerification{Source: req.Source, Kind: sourceKindOf(req.Source), Score: res.Score, Label: res.Label, Q: 1,
		Reasons: reasonViews(res.Reasons), History: scoreDays(hist)}
	if err := s.sourceStanding(ctx, req.Source, &out); err != nil {
		return adsv1.SourceVerification{}, err
	}
	rows, err := s.store.RecentJoins(ctx, req.Source, 0, recent)
	if err != nil {
		return adsv1.SourceVerification{}, s.storeErr("recent joins", err)
	}
	out.Recent = joinSamples(rows)
	return out, nil
}

// VerifyUser answers svc.v1.ads.verify.user.
func (s *Service) VerifyUser(ctx context.Context, req adsv1.VerifyUserRequest) (adsv1.UserVerification, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.UserVerification{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.UserVerification{}, fault(CodeInvalidArgument, "%v", err)
	}
	recent := req.Recent
	if recent == 0 {
		recent = 20
	}
	score, reasons, err := s.userScore(ctx, req.User)
	if err != nil {
		return adsv1.UserVerification{}, err
	}
	banned, err := s.store.Banned(ctx, adsv1.BanUser, req.User)
	if err != nil {
		return adsv1.UserVerification{}, s.storeErr("ban", err)
	}
	joins, voided, err := s.store.UserTotals(ctx, req.User)
	if err != nil {
		return adsv1.UserVerification{}, s.storeErr("totals", err)
	}
	rows, err := s.store.RecentJoins(ctx, "", req.User, recent)
	if err != nil {
		return adsv1.UserVerification{}, s.storeErr("recent joins", err)
	}
	return adsv1.UserVerification{User: req.User, Score: score, Label: trust.Label(score), Reasons: reasonViews(reasons),
		Recent: joinSamples(rows), Banned: banned, Joins: joins, Voided: voided}, nil
}

// Audit answers svc.v1.ads.audit: the append-only log, newest first.
func (s *Service) Audit(ctx context.Context, req adsv1.AuditRequest) (adsv1.AuditPage, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.AuditPage{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.AuditPage{}, fault(CodeInvalidArgument, "%v", err)
	}
	limit := req.Limit
	if limit == 0 {
		limit = 50
	}
	rows, err := s.store.Audit(ctx, store.AuditFilter{By: req.By, ID: req.ID, Kinds: req.Kinds, From: req.From, To: req.To, Before: cursorID(req.Cursor), Limit: limit})
	if err != nil {
		return adsv1.AuditPage{}, s.storeErr("audit", err)
	}
	out := adsv1.AuditPage{Items: make([]adsv1.AuditEvent, 0, len(rows))}
	for _, r := range rows {
		ev := adsv1.AuditEvent{ID: r.ID, At: r.At, Kind: r.Kind, Actor: r.Actor, Campaign: r.Campaign, Chat: r.Chat, User: r.User, Source: r.Source,
			WalletKey: r.WalletKey, Detail: r.Detail}
		if r.Minor != nil {
			m := money(r.Asset, *r.Minor)
			ev.Amount = &m
		}
		out.Items = append(out.Items, ev)
	}
	if len(rows) == limit {
		out.Next = strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	return out, nil
}

// ── the chat owner's view ──────────────────────────────────────────────────

func ownerID(user string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(user, "user:"), 10, 64)
	if err != nil || n <= 0 {
		return 0, fault(CodeInvalidArgument, "user must be \"user:<telegram id>\"")
	}
	return n, nil
}

// ownerState is a chat's state in the owner's words.
func ownerState(state string) string {
	switch state {
	case store.ChatMeasuring, store.ChatReview:
		return "pending"
	case store.ChatSuspicious, store.ChatBanned:
		return "paused"
	}
	return state
}

func (s *Service) myChat(ctx context.Context, c store.PubChat, st store.Settings) (adsv1.MyChat, error) {
	t, err := s.store.Totals(ctx, c.Source(), c.ID)
	if err != nil {
		return adsv1.MyChat{}, s.storeErr("totals", err)
	}
	accrued, err := s.pendingFor(ctx, c.Source(), st.Policy())
	if err != nil {
		return adsv1.MyChat{}, err
	}
	return adsv1.MyChat{ID: c.ID, Kind: c.Kind, Title: c.Title, Username: c.Username, Members: c.Members, State: ownerState(c.State),
		Approval: c.Approval, Windows: c.Windows, DailyCap: c.DailyCap, MaxCap: st.DailyCap(),
		Earned: money(st.Asset, t.EarnedMinor), Pending: money(st.Asset, t.HeldMinor+accrued)}, nil
}

func (s *Service) ownedChats(ctx context.Context, owner int64) ([]store.PubChat, error) {
	chats, _, err := s.store.PublisherChats(ctx, store.ChatFilter{Owner: owner, Limit: 200})
	return chats, s.wrapErr("chats", err)
}

// MyChats answers svc.v1.ads.publisher.mine.
func (s *Service) MyChats(ctx context.Context, req adsv1.MyChatsRequest) (adsv1.MyChatList, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.MyChatList{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.MyChatList{}, fault(CodeInvalidArgument, "%v", err)
	}
	owner, err := ownerID(req.User)
	if err != nil {
		return adsv1.MyChatList{}, err
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.MyChatList{}, s.storeErr("settings", err)
	}
	chats, err := s.ownedChats(ctx, owner)
	if err != nil {
		return adsv1.MyChatList{}, err
	}
	out := adsv1.MyChatList{Items: make([]adsv1.MyChat, 0, len(chats)), ChannelBotURL: s.cfg.ChannelBotURL, GroupBotURL: s.cfg.GroupBotURL}
	for _, c := range chats {
		m, err := s.myChat(ctx, c, st)
		if err != nil {
			return adsv1.MyChatList{}, err
		}
		out.Items = append(out.Items, m)
	}
	return out, nil
}

// MyChatUpdate answers svc.v1.ads.publisher.mine.update. An owner may change
// how the chat is asked and when, and lower the daily cap — never raise it.
func (s *Service) MyChatUpdate(ctx context.Context, req adsv1.MyChatUpdate) (adsv1.MyChat, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.MyChat{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.MyChat{}, fault(CodeInvalidArgument, "%v", err)
	}
	owner, err := ownerID(req.User)
	if err != nil {
		return adsv1.MyChat{}, err
	}
	c, err := s.store.PublisherChat(ctx, req.ChatID)
	if err != nil || c.Owner != owner {
		return adsv1.MyChat{}, fault(CodeNotFound, "chat: not found") // not yours is not found
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.MyChat{}, s.storeErr("settings", err)
	}
	if req.DailyCap != nil && *req.DailyCap > st.DailyCap() {
		return adsv1.MyChat{}, fault(CodeInvalidArgument, "the daily cap is at most %d", st.DailyCap())
	}
	if _, err := s.store.PatchChat(ctx, c.ID, store.ChatPatch{Approval: req.Approval, Windows: req.Windows, DailyCap: req.DailyCap}); err != nil {
		return adsv1.MyChat{}, s.storeErr("update chat", err)
	}
	s.audit(ctx, store.AuditRow{Kind: adsv1.AuditReview, Actor: ownerParty(owner), Chat: c.ID, User: owner, Source: c.Source(), Detail: "owner changed settings"})
	c, err = s.store.PublisherChat(ctx, c.ID)
	if err != nil {
		return adsv1.MyChat{}, s.storeErr("chat", err)
	}
	return s.myChat(ctx, c, st)
}

// MyEarnings answers svc.v1.ads.publisher.mine.earnings.
func (s *Service) MyEarnings(ctx context.Context, req adsv1.MyChatsRequest) (adsv1.MyEarnings, error) {
	if err := s.service(ctx, req.Caller); err != nil {
		return adsv1.MyEarnings{}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.MyEarnings{}, fault(CodeInvalidArgument, "%v", err)
	}
	owner, err := ownerID(req.User)
	if err != nil {
		return adsv1.MyEarnings{}, err
	}
	st, err := s.store.Settings(ctx)
	if err != nil {
		return adsv1.MyEarnings{}, s.storeErr("settings", err)
	}
	chats, err := s.ownedChats(ctx, owner)
	if err != nil {
		return adsv1.MyEarnings{}, err
	}
	out := adsv1.MyEarnings{Chats: []adsv1.ChatEarning{}}
	var earned, pending int64
	for _, c := range chats {
		t, err := s.store.Totals(ctx, c.Source(), c.ID)
		if err != nil {
			return adsv1.MyEarnings{}, s.storeErr("totals", err)
		}
		accrued, err := s.pendingFor(ctx, c.Source(), st.Policy())
		if err != nil {
			return adsv1.MyEarnings{}, err
		}
		earned += t.EarnedMinor
		pending += t.HeldMinor + accrued
		out.Chats = append(out.Chats, adsv1.ChatEarning{ChatID: c.ID, Title: c.Title, Earned: money(st.Asset, t.EarnedMinor),
			Pending: money(st.Asset, t.HeldMinor+accrued), Joins: t.Joins})
	}
	out.Total, out.Pending = money(st.Asset, earned), money(st.Asset, pending)
	return out, nil
}

// sourceStanding fills a verification with the source's stored quality and ban.
func (s *Service) sourceStanding(ctx context.Context, source string, out *adsv1.SourceVerification) error {
	if _, id, ok := store.ParseSource(source); ok {
		c, err := s.store.PublisherChat(ctx, id)
		if err != nil {
			return s.storeErr("chat", err)
		}
		out.Q, out.Banned = c.Q, c.State == store.ChatBanned
		return nil
	}
	q, _, err := s.store.BotQuality(ctx, source)
	if err != nil {
		return s.storeErr("bot quality", err)
	}
	out.Q = q
	return nil
}
