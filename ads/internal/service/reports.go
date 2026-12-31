package service

// Reports by id (svc.v1.ads.report.*). Who may see what:
//
//   - an operator: every report, everything, and the list of people;
//   - the advertiser of the campaign: its report and its parts, no people;
//   - the owner of a bot or chat: that part only, no people;
//   - anyone, for a report whose sharing is on: the read-only copy.
//
// Knowing an id gives nothing by itself: a report one may not see is "not
// found". The sections the operator hid are left out of the answer for all but
// operators.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/store"
)

type viewer int

const (
	asOperator viewer = iota
	asAdvertiser
	asOwner
	asShared
)

var errNoReport = fault(CodeNotFound, "report: not found")

// reportRun opens a report id for whoever asks.
func (s *Service) reportRun(ctx context.Context, caller adsv1.Caller, user, id string, shared bool) (store.ReportRun, store.Campaign, viewer, error) {
	fail := func(err error) (store.ReportRun, store.Campaign, viewer, error) {
		return store.ReportRun{}, store.Campaign{}, 0, err
	}
	if err := s.service(ctx, caller); err != nil {
		return fail(err)
	}
	if user == "" && !shared {
		if err := s.operator(ctx, caller); err != nil {
			return fail(err)
		}
	}
	run, err := s.store.Run(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return fail(errNoReport)
	}
	if err != nil {
		return fail(s.storeErr("report", err))
	}
	c, err := s.store.Campaign(ctx, run.Campaign)
	if err != nil {
		return fail(s.storeErr("report", err))
	}
	switch {
	case shared:
		if run.Shared {
			return run, c, asShared, nil
		}
	case user == "":
		return run, c, asOperator, nil
	case c.Advertiser == user:
		return run, c, asAdvertiser, nil
	case run.Instance != "":
		owner, err := s.store.InstanceOwner(ctx, run.Instance)
		if err != nil {
			return fail(s.storeErr("report", err))
		}
		if owner == user {
			return run, c, asOwner, nil
		}
	}
	return fail(errNoReport)
}

// Reports answers svc.v1.ads.report.list.
func (s *Service) Reports(ctx context.Context, req adsv1.ReportsRequest) (adsv1.ReportList, error) {
	none := adsv1.ReportList{Items: []adsv1.ReportRow{}}
	if err := s.service(ctx, req.Caller); err != nil {
		return none, err
	}
	f := store.RunFilter{Only: req.Campaign, Query: strings.TrimSpace(req.Query), Offset: max(req.Offset, 0), Limit: adsv1.ReportPageSize}
	var err error
	switch {
	case req.User == "":
		if err := s.operator(ctx, req.Caller); err != nil {
			return none, err
		}
		f.Instance = req.Instance
	case req.Instance != "":
		owner, err := s.store.InstanceOwner(ctx, req.Instance)
		if err != nil {
			return none, s.storeErr("reports", err)
		}
		if owner != req.User {
			return none, fault(CodeNotFound, "instance: not found")
		}
		f.Instance = req.Instance
	default:
		f.Advertiser = req.User
	}
	if f.Instance != "" {
		err = s.store.EnsureInstanceRuns(ctx, f.Instance)
	} else {
		err = s.store.EnsureRuns(ctx, 0)
	}
	if err != nil {
		return none, s.storeErr("reports", err)
	}
	rows, total, err := s.store.Runs(ctx, f)
	if err != nil {
		return none, s.storeErr("reports", err)
	}
	return adsv1.ReportList{Items: s.reportRows(ctx, rows), Total: total}, nil
}

func (s *Service) reportRows(ctx context.Context, rows []store.RunRow) []adsv1.ReportRow {
	out := make([]adsv1.ReportRow, 0, len(rows))
	for _, r := range rows {
		state, reason := s.runState(r.State, store.Caps{StartAt: r.StartAt, EndedAt: r.EndedAt, EndReason: r.EndReason})
		out = append(out, adsv1.ReportRow{ID: r.ID, Label: s.runLabel(ctx, r.Title, r.Instance), Campaign: r.Campaign, Instance: r.Instance,
			Run: r.RunNo, Kind: r.Kind, State: state, EndReason: reason, StartedAt: r.CreatedAt})
	}
	return out
}

// runLabel names a part by its chat's title, or else by the bot.
func (s *Service) runLabel(ctx context.Context, title, instance string) string {
	if instance == "" {
		return title
	}
	if chat, ok := publisherChatID(instance); ok {
		if c, err := s.store.PublisherChat(ctx, chat); err == nil {
			return title + " · " + c.Title
		}
	}
	return title + " · " + instance
}

func publisherChatID(instance string) (int64, bool) {
	kind, id, ok := strings.Cut(instance, ":")
	if !ok || kind != "chan" && kind != "grp" {
		return 0, false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return n, err == nil
}

// runState is running, waiting or ended, and why.
func (s *Service) runState(campaign string, caps store.Caps) (string, string) {
	switch {
	case campaign == store.CampaignDeleted:
		if caps.EndedAt != nil {
			return "ended", caps.EndReason
		}
		return "ended", adsv1.EndManual
	case campaign == store.CampaignRejected:
		return "ended", adsv1.EndRemoved
	case caps.EndedAt != nil:
		return "ended", caps.EndReason
	case caps.EndAt != nil && !caps.EndAt.After(s.now()):
		return "ended", adsv1.EndTime
	case campaign == store.CampaignPending, campaign == store.CampaignPaused, caps.StartAt != nil && caps.StartAt.After(s.now()):
		return "waiting", ""
	}
	return "running", ""
}

// Report answers svc.v1.ads.report.get.
func (s *Service) Report(ctx context.Context, req adsv1.ReportRequest) (adsv1.Report, error) {
	if err := req.Validate(); err != nil {
		return adsv1.Report{}, fault(CodeInvalidArgument, "%v", err)
	}
	run, c, as, err := s.reportRun(ctx, req.Caller, req.User, req.ID, req.Shared)
	if err != nil {
		return adsv1.Report{}, err
	}
	var hidden []string
	if as != asOperator {
		if hidden, err = s.store.HiddenSections(ctx); err != nil {
			return adsv1.Report{}, s.storeErr("report", err)
		}
	}
	out, err := s.buildReport(ctx, run, c, func(section string) bool { return !slices.Contains(hidden, section) })
	if err != nil {
		return adsv1.Report{}, s.storeErr("report", err)
	}
	out.Users = as == asOperator && c.Kind == store.KindJoin
	out.CanShare = as == asOperator || as == asAdvertiser
	if name := s.adsBotName(); out.CanShare && run.Shared && name != "" {
		out.ShareURL = "https://t.me/" + name + "?start=r_" + run.ID
	}
	if as != asOperator {
		for i := range out.Gaps {
			out.Gaps[i].ByUser = ""
		}
		if out.Outage != nil {
			out.Outage.ByUser = ""
		}
	}
	if run.Instance == "" && (as == asOperator || as == asAdvertiser) {
		if err := s.store.EnsureRuns(ctx, c.ID); err != nil {
			return adsv1.Report{}, s.storeErr("report", err)
		}
		rows, _, err := s.store.Runs(ctx, store.RunFilter{Campaign: c.ID, Run: run.RunNo, Limit: 500})
		if err != nil {
			return adsv1.Report{}, s.storeErr("report", err)
		}
		out.Parts = s.reportRows(ctx, rows)
	}
	return out, nil
}

// buildReport reads one run's figures; a section has says no to is not filled.
func (s *Service) buildReport(ctx context.Context, run store.ReportRun, c store.Campaign, has func(string) bool) (adsv1.Report, error) {
	caps, err := s.store.CampaignCaps(ctx, c.ID, run.RunNo)
	if err != nil {
		return adsv1.Report{}, err
	}
	closed := caps.Run < caps.Current
	out := adsv1.Report{ID: run.ID, Label: s.runLabel(ctx, c.Title, run.Instance), Campaign: c.ID, Instance: run.Instance,
		Kind: c.Kind, Run: caps.Run, Closed: closed, Shared: run.Shared, Parts: []adsv1.ReportRow{}}
	out.State, out.EndReason = s.runState(c.State, caps)
	if closed {
		out.State, out.EndReason = "ended", caps.EndReason
	}
	chatRun, isChat := publisherChatID(run.Instance)
	if isChat {
		if err := s.fillPost(ctx, &out, c, chatRun, caps); err != nil {
			return out, err
		}
	}
	if has(adsv1.ShowTimes) {
		from := c.CreatedAt
		if caps.From != nil {
			from = *caps.From
		}
		out.Times = &adsv1.ReportTimes{StartedAt: from, CountedFrom: from, EndedAt: caps.EndedAt, StartAt: caps.StartAt, EndAt: caps.EndAt}
	}

	join := c.Kind == store.KindJoin
	var f store.RunFigures
	if join {
		f, err = s.store.JoinFigures(ctx, c.ID, c.ChatID, run.Instance, caps)
	} else {
		f.Viewers, err = s.store.ViewFigures(ctx, c.ID, run.Instance, caps)
	}
	if err != nil {
		return out, err
	}
	// Telegram does not say who saw a channel post, and a view campaign has no
	// members: such a figure is named as unavailable, never shown as 0.
	viewable := !isChat
	switch {
	case !viewable:
		out.Unavailable = append(out.Unavailable, adsv1.ShowViewers)
	case has(adsv1.ShowViewers):
		out.Viewers = &f.Viewers
	}
	if !join {
		out.Unavailable = append(out.Unavailable, adsv1.ShowMembers, adsv1.ShowLeft)
	} else {
		left := f.Joined - f.StillIn
		if has(adsv1.ShowMembers) {
			out.Joined, out.StillIn = &f.Joined, &f.StillIn
		}
		if has(adsv1.ShowLeft) {
			out.Left = &left
		}
	}
	// Caps are the campaign's, so what remains is only on the whole of it.
	if has(adsv1.ShowRemaining) && run.Instance == "" {
		room := func(most, have int) *int {
			n := max(most-have, 0)
			return &n
		}
		rem := adsv1.ReportRemaining{}
		if join && caps.MaxMembers > 0 && has(adsv1.ShowMembers) {
			rem.Members = room(caps.MaxMembers, f.Joined)
		}
		if caps.MaxViewers > 0 && has(adsv1.ShowViewers) {
			rem.Viewers = room(caps.MaxViewers, f.Viewers)
		}
		out.Remaining = &rem
	}
	if has(adsv1.ShowChart) {
		days, err := s.store.Chart(ctx, s.now(), c.ID, c.ChatID, run.Instance, caps)
		if err != nil {
			return out, err
		}
		for _, d := range days {
			day := adsv1.ReportDay{Day: d.Day}
			if viewable && has(adsv1.ShowViewers) {
				day.Views = d.Views
			}
			if join && has(adsv1.ShowMembers) {
				day.Joined = d.Joined
			}
			if join && has(adsv1.ShowLeft) {
				day.Left = d.Left
			}
			out.Chart = append(out.Chart, day)
		}
	}
	if !join {
		return out, nil
	}
	gaps, err := s.store.RunGaps(ctx, c.ChatID, run.Instance, caps)
	if err != nil {
		return out, err
	}
	for _, g := range gaps {
		out.Gaps = append(out.Gaps, adsv1.ReportGap{ValidUntil: g.ValidUntil, FoundAt: g.DetectedAt, ByUser: g.ByUser,
			ReturnedAt: g.ReturnedAt, ClosedAt: g.ClosedAt, Total: g.Total, Done: g.Done})
	}
	if i := slices.IndexFunc(out.Gaps, func(g adsv1.ReportGap) bool { return g.ClosedAt == nil }); i >= 0 {
		open := out.Gaps[i]
		out.Outage = &open
	}
	return out, nil
}

// fillPost adds the banner as sent in one chat.
func (s *Service) fillPost(ctx context.Context, out *adsv1.Report, c store.Campaign, chat int64, w store.Caps) error {
	p, err := s.store.RunPost(ctx, c.ID, chat)
	if errors.Is(err, store.ErrNotFound) {
		return nil // the chat brought joins without a post of ours
	}
	if err != nil {
		return err
	}
	// a post belongs to the runs it was up in
	if w.From != nil && p.RemovedAt != nil && p.RemovedAt.Before(*w.From) || w.To != nil && !p.CreatedAt.Before(*w.To) {
		return nil
	}
	var creative adsv1.Creative
	if len(p.Snapshot) > 0 {
		if err := json.Unmarshal(p.Snapshot, &creative); err != nil {
			return err
		}
	}
	post := &adsv1.ReportPost{State: p.State, Reason: p.Reason, Chat: p.ChatTitle, Text: creative.Text, Photo: creative.PhotoSHA,
		PlannedAt: p.CreatedAt, SentAt: p.PostedAt, RemovedAt: p.RemovedAt, ExpiresAt: p.ExpiresAt, LostAt: p.LostAt}
	if p.PostedAt != nil {
		post.Sends = 1
		until := s.now()
		for _, t := range []*time.Time{p.RemovedAt, p.LostAt} {
			if t != nil && t.Before(until) {
				until = *t
			}
		}
		post.Seconds = max(int64(until.Sub(*p.PostedAt)/time.Second), 0)
		if p.State == "posted" && p.LostAt == nil {
			post.Remaining = max(int64(p.ExpiresAt.Sub(s.now())/time.Second), 0)
		}
		if p.Username != "" && p.MessageID != 0 {
			post.Link = "https://t.me/" + p.Username + "/" + strconv.Itoa(p.MessageID)
		}
	}
	out.Post = post
	if out.Closed {
		return nil // the run's own end stands
	}
	switch {
	case p.State == "skipped":
		out.State, out.EndReason = "ended", adsv1.EndNotSent
	case p.State == "removed" && p.RemovedAt != nil && !p.RemovedAt.Before(p.ExpiresAt):
		out.State, out.EndReason = "ended", adsv1.EndFinished
	case p.State == "removed":
		out.State, out.EndReason = "ended", adsv1.EndManual
	case p.LostAt != nil:
		out.State, out.EndReason = "ended", adsv1.EndBotLeft
	}
	return nil
}

// ReportUsers answers svc.v1.ads.report.users: operators only.
func (s *Service) ReportUsers(ctx context.Context, req adsv1.ReportUsersRequest) (adsv1.ReportUsers, error) {
	none := adsv1.ReportUsers{Items: []adsv1.ReportStay{}}
	if err := s.operator(ctx, req.Caller); err != nil {
		return none, err
	}
	run, c, _, err := s.reportRun(ctx, req.Caller, "", req.ID, false)
	if err != nil {
		return none, err
	}
	if c.Kind != store.KindJoin {
		return none, nil
	}
	var user int64
	if q := strings.TrimSpace(req.Query); q != "" {
		if user, err = strconv.ParseInt(q, 10, 64); err != nil || user <= 0 {
			return none, nil // not a user id: nobody
		}
	}
	offset, limit := max(req.Offset, 0), adsv1.ReportPageSize
	if req.All {
		offset, limit = 0, adsv1.ReportExportMax
	}
	caps, err := s.store.CampaignCaps(ctx, c.ID, run.RunNo)
	if err != nil {
		return none, s.storeErr("report people", err)
	}
	stays, total, err := s.store.RunStays(ctx, s.now(), c.ChatID, run.Instance, user, caps, offset, limit)
	if err != nil {
		return none, s.storeErr("report people", err)
	}
	out := adsv1.ReportUsers{Items: make([]adsv1.ReportStay, 0, len(stays)), Total: total}
	for _, r := range stays {
		source := r.Instance
		if r.Link != "" {
			source += " · " + r.Link
		}
		out.Items = append(out.Items, adsv1.ReportStay{UserID: r.UserID, JoinedAt: r.JoinedAt, LeftAt: r.LeftAt,
			LeftApprox: r.LeftAt != nil && !r.LeftExact, Seconds: r.Seconds, Source: source, Void: r.VoidReason, In: r.LeftAt == nil})
	}
	return out, nil
}

// ShareReport answers svc.v1.ads.report.share: the advertiser or an operator.
func (s *Service) ShareReport(ctx context.Context, req adsv1.ReportShare) (adsv1.Report, error) {
	run, c, as, err := s.reportRun(ctx, req.Caller, req.User, req.ID, false)
	if err != nil {
		return adsv1.Report{}, err
	}
	if as != asOperator && as != asAdvertiser {
		return adsv1.Report{}, errNoReport
	}
	if run.Shared != req.On {
		if err := s.store.ShareRun(ctx, run.ID, req.On); err != nil {
			return adsv1.Report{}, s.storeErr("share", err)
		}
		if err := s.auditReport(ctx, "report_share", req.By, c.ID, run.ID+" "+strconv.FormatBool(req.On)); err != nil {
			return adsv1.Report{}, err
		}
	}
	return s.Report(ctx, adsv1.ReportRequest{Caller: req.Caller, User: req.User, ID: run.ID})
}

func (s *Service) auditReport(ctx context.Context, kind, by string, campaign int64, detail string) error {
	if by == "" {
		by = "unknown"
	}
	if err := s.store.AddAudit(ctx, store.AuditRow{At: s.now(), Kind: kind, Actor: by, Campaign: campaign, Detail: detail}); err != nil {
		return s.storeErr("audit", err)
	}
	return nil
}

func limitsView(c store.Caps) adsv1.ReportLimits {
	return adsv1.ReportLimits{MaxMembers: c.MaxMembers, MaxViewers: c.MaxViewers, StartAt: c.StartAt, EndAt: c.EndAt, EndedAt: c.EndedAt, EndReason: c.EndReason}
}

// ReportLimits answers svc.v1.ads.report.limits: those of the report's run.
func (s *Service) ReportLimits(ctx context.Context, req adsv1.ReportRequest) (adsv1.ReportLimits, error) {
	run, c, as, err := s.reportRun(ctx, req.Caller, req.User, req.ID, false)
	if err != nil {
		return adsv1.ReportLimits{}, err
	}
	if as != asOperator && as != asAdvertiser {
		return adsv1.ReportLimits{}, errNoReport
	}
	caps, err := s.store.CampaignCaps(ctx, c.ID, run.RunNo)
	if err != nil {
		return adsv1.ReportLimits{}, s.storeErr("limits", err)
	}
	return limitsView(caps), nil
}

// SaveReportLimits answers svc.v1.ads.report.limits.save. On a campaign a cap
// has ended, saving starts it again: a new run, with its own report id, whose
// people and caps count from now.
func (s *Service) SaveReportLimits(ctx context.Context, req adsv1.SaveReportLimits) (adsv1.ReportLimits, error) {
	var none adsv1.ReportLimits
	if err := req.Validate(); err != nil {
		return none, fault(CodeInvalidArgument, "%v", err)
	}
	run, c, as, err := s.reportRun(ctx, req.Caller, req.User, req.ID, false)
	if err != nil {
		return none, err
	}
	if as != asOperator && as != asAdvertiser {
		return none, errNoReport
	}
	if run.Instance != "" {
		return none, fault(CodeFailedPrecondition, "limits are set on the whole campaign")
	}
	l := req.Limits
	now := s.now()
	if l.EndAt != nil && !l.EndAt.After(now) {
		return none, fault(CodeInvalidArgument, "the end time has passed")
	}
	cur, err := s.store.CampaignCaps(ctx, c.ID, 0)
	if err != nil {
		return none, s.storeErr("limits", err)
	}
	if run.RunNo != cur.Current {
		return none, fault(CodeFailedPrecondition, "this run is over; open the campaign's current report")
	}
	want := store.Caps{MaxMembers: l.MaxMembers, MaxViewers: l.MaxViewers, StartAt: l.StartAt, EndAt: l.EndAt}
	kind := "report_limits"
	if cur.EndedAt == nil {
		err = s.store.SetCaps(ctx, c.ID, want, now)
	} else {
		kind = "report_restart"
		switch {
		case c.State == store.CampaignDeleted || c.State == store.CampaignRejected:
			return none, fault(CodeFailedPrecondition, "the campaign was ended")
		case !c.Platform() && c.Remaining() <= 0:
			return none, fault(CodeFailedPrecondition, "the campaign has no budget left; add budget first")
		}
		// every part of the closing run keeps an id
		if err = s.store.EnsureRuns(ctx, c.ID); err == nil {
			err = s.store.StartRun(ctx, c.ID, want, now)
		}
	}
	if errors.Is(err, store.ErrConflict) {
		return none, fault(CodeFailedPrecondition, "the campaign changed; open its report again")
	}
	if err != nil {
		return none, s.storeErr("limits", err)
	}
	detail, _ := json.Marshal(l)
	if err := s.auditReport(ctx, kind, req.By, c.ID, string(detail)); err != nil {
		return none, err
	}
	s.CloseEnded(ctx) // tell of a cap the save found already reached
	caps, err := s.store.CampaignCaps(ctx, c.ID, 0)
	if err != nil {
		return none, s.storeErr("limits", err)
	}
	out := limitsView(caps)
	if kind == "report_restart" {
		if err := s.store.EnsureRuns(ctx, c.ID); err != nil {
			return none, s.storeErr("limits", err)
		}
		rows, _, err := s.store.Runs(ctx, store.RunFilter{Only: c.ID, Run: caps.Run, Limit: 1})
		if err != nil {
			return none, s.storeErr("limits", err)
		}
		if len(rows) == 1 {
			out.ReportID = rows[0].ID
		}
	}
	return out, nil
}

// CloseEnded ends what has reached a limit and tells each advertiser. A notice
// that could not be sent is tried again later.
func (s *Service) CloseEnded(ctx context.Context) {
	due, err := s.store.EndDue(ctx, s.now())
	if err != nil {
		s.log.Error("ending campaigns failed", "err", err)
		return
	}
	for _, e := range due {
		if s.onEnded == nil {
			return // nobody to tell with: the claim runs out and is taken again
		}
		c, err := s.store.Campaign(ctx, e.Campaign)
		if err != nil {
			continue
		}
		caps, err := s.store.CampaignCaps(ctx, e.Campaign, 0)
		if err != nil {
			continue
		}
		if err := s.onEnded(ctx, c.Advertiser, c.Title, caps.EndReason); err != nil {
			s.log.Warn("advertiser not told the campaign ended", "campaign", e.Campaign, "err", err)
			continue
		}
		if err := s.store.ToldEnded(ctx, e); err != nil {
			s.log.Error("ended notice sent but not recorded", "campaign", e.Campaign, "err", err)
		}
	}
}

// OnEnded is told when a limit ended a campaign.
func (s *Service) OnEnded(fn func(ctx context.Context, advertiser, title, reason string) error) {
	s.onEnded = fn
}

// ReportSections answers svc.v1.ads.report.sections: operators only.
func (s *Service) ReportSections(ctx context.Context, req adsv1.AdminRequest) (adsv1.ReportSections, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, err
	}
	hidden, err := s.store.HiddenSections(ctx)
	if err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, s.storeErr("report sections", err)
	}
	return adsv1.ReportSections{Hidden: hidden}, nil
}

// SaveReportSections answers svc.v1.ads.report.sections.save.
func (s *Service) SaveReportSections(ctx context.Context, req adsv1.SaveReportSections) (adsv1.ReportSections, error) {
	if err := s.operator(ctx, req.Caller); err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, err
	}
	if err := req.Validate(); err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, fault(CodeInvalidArgument, "%v", err)
	}
	if err := s.store.SetHiddenSections(ctx, req.Hidden); err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, s.storeErr("report sections", err)
	}
	if err := s.auditReport(ctx, "report_sections", req.By, 0, strings.Join(req.Hidden, ",")); err != nil {
		return adsv1.ReportSections{Hidden: []string{}}, err
	}
	return adsv1.ReportSections{Hidden: append([]string{}, req.Hidden...)}, nil
}

func (s *Service) adsBotName() string {
	if s.cfg.AdsBotName != nil {
		if now := s.cfg.AdsBotName(); now != "" {
			return now
		}
	}
	return s.cfg.AdsBotUsername
}
