package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/ads/internal/auth"
	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/service"
)

// reportRig is the linked campaign, advertised by user:100, with three people
// joined through inst_paid's link.
func reportRig(t *testing.T) (*rig, string, int64) {
	t.Helper()
	r, name := gapRig(t)
	id := int64(r.count(t, `select id from campaigns where chat_id = $1`, linkChat))
	if _, err := r.store.Pool().Exec(context.Background(), `update campaigns set advertiser = 'user:100', budget_minor = 1000000000 where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	for _, u := range []int64{1, 2, 3} {
		r.report(t, name, u, false, r.now)
	}
	return r, name, id
}

func (r *rig) reportIDs(t *testing.T, campaign int64) (whole, part string) {
	t.Helper()
	ctx := context.Background()
	list, err := r.svc.Reports(ctx, adsv1.ReportsRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range list.Items {
		if row.Campaign == campaign {
			whole = row.ID
		}
	}
	rep, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rep.Parts {
		if p.Instance == "inst_paid" {
			part = p.ID
		}
	}
	if whole == "" || part == "" {
		t.Fatalf("ids %q %q of %+v", whole, part, rep.Parts)
	}
	return whole, part
}

func TestAReportIDAloneGivesNothing(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	whole, part := r.reportIDs(t, id)
	other := adsv1.Caller{ServiceID: "panel", ServiceKey: "wrong"}
	bot := adsv1.Caller{ServiceID: "adsbot", ServiceKey: auth.ComputeServiceKey("secret", "adsbot")}
	get := func(req adsv1.ReportRequest) error { _, err := r.svc.Report(ctx, req); return err }

	for name, req := range map[string]adsv1.ReportRequest{
		"a stranger":                 {Caller: r.hub, User: "user:999", ID: whole},
		"a bad key":                  {Caller: other, User: "user:100", ID: whole},
		"no user, not an operator":   {Caller: bot, ID: whole},
		"not shared":                 {Caller: bot, ID: whole, Shared: true},
		"the bot owner on the whole": {Caller: r.hub, User: "user:7", ID: whole},
		"another part's owner":       {Caller: r.hub, User: "user:999", ID: part},
	} {
		if get(req) == nil {
			t.Errorf("%s opened the report", name)
		}
	}
	if _, err := r.svc.ReportUsers(ctx, adsv1.ReportUsersRequest{Caller: bot, ID: whole}); err == nil {
		t.Error("a non-operator read the people")
	}
	if _, err := r.svc.ReportSections(ctx, adsv1.AdminRequest{Caller: bot}); err == nil {
		t.Error("a non-operator read the settings")
	}
	if _, err := r.svc.Reports(ctx, adsv1.ReportsRequest{Caller: r.hub, User: "user:999", Instance: "inst_paid"}); err == nil {
		t.Error("a stranger listed a bot's reports")
	}

	adv, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, User: "user:100", ID: whole})
	if err != nil || adv.Users || *adv.Joined != 3 || len(adv.Parts) == 0 || !adv.CanShare {
		t.Fatalf("advertiser: %+v %v", adv, err)
	}
	owner, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, User: "user:7", ID: part})
	if err != nil || owner.Users || owner.CanShare || len(owner.Parts) != 0 || *owner.Joined != 3 {
		t.Fatalf("owner: %+v %v", owner, err)
	}
	if _, err := r.svc.ShareReport(ctx, adsv1.ReportShare{Caller: r.hub, User: "user:7", ID: part, On: true}); err == nil {
		t.Error("the bot owner shared the report")
	}
	if _, err := r.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r.hub, User: "user:7", ID: part, By: "user:7"}); err == nil {
		t.Error("the bot owner set limits")
	}
}

func TestSharingAndHiddenSections(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	bot := adsv1.Caller{ServiceID: "adsbot", ServiceKey: auth.ComputeServiceKey("secret", "adsbot")}
	open := adsv1.ReportRequest{Caller: bot, ID: whole, Shared: true}
	if _, err := r.svc.ShareReport(ctx, adsv1.ReportShare{Caller: r.hub, User: "user:100", ID: whole, On: true, By: "user:100"}); err != nil {
		t.Fatal(err)
	}
	got, err := r.svc.Report(ctx, open)
	if err != nil || got.Users || got.CanShare || got.ShareURL != "" || len(got.Parts) != 0 || *got.Joined != 3 {
		t.Fatalf("shared: %+v %v", got, err)
	}
	if _, err := r.svc.SaveReportSections(ctx, adsv1.SaveReportSections{Caller: r.hub, By: "op",
		Hidden: []string{adsv1.ShowMembers, adsv1.ShowTimes, adsv1.ShowViewers}}); err != nil {
		t.Fatal(err)
	}
	got, err = r.svc.Report(ctx, open)
	if err != nil || got.Joined != nil || got.StillIn != nil || got.Times != nil || got.Viewers != nil || got.Left == nil {
		t.Fatalf("hidden: %+v %v", got, err)
	}
	for _, d := range got.Chart {
		if d.Joined != 0 || d.Views != 0 {
			t.Fatalf("a hidden figure in the chart: %+v", d)
		}
	}
	if op, _ := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole}); op.Joined == nil || op.Times == nil {
		t.Fatalf("the operator lost sections: %+v", op)
	}
	if _, err := r.svc.ShareReport(ctx, adsv1.ReportShare{Caller: r.hub, User: "user:100", ID: whole, On: false, By: "user:100"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Report(ctx, open); err == nil {
		t.Fatal("still shared after it was turned off")
	}
	if n := r.count(t, `select count(*) from audit_events where kind in ('report_share', 'report_sections')`); n != 3 {
		t.Fatalf("audit lines: %d", n)
	}
}

func TestTheReportCountsWhatIsPaid(t *testing.T) {
	r, name, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	r.now = r.now.Add(gapDay)
	r.report(t, name, 1, true, r.now)
	r.now = r.now.Add(3 * gapDay)
	r.report(t, name, 1, false, r.now)
	r.now = r.now.Add(gapDay)

	rep, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole})
	if err != nil || *rep.Joined != 3 || *rep.StillIn != 3 || *rep.Left != 0 {
		t.Fatalf("report %+v %v", rep, err)
	}
	people, err := r.svc.ReportUsers(ctx, adsv1.ReportUsersRequest{Caller: r.hub, ID: whole, Query: "1"})
	if err != nil || people.Total != 2 {
		t.Fatalf("a rejoin is its own row: %+v %v", people, err)
	}
	var seconds int64
	for _, s := range people.Items {
		seconds += s.Seconds
	}
	if paid := r.stayed(t, 1); time.Duration(seconds)*time.Second != paid || paid != 2*gapDay {
		t.Fatalf("report %ds, paid for %v", seconds, paid)
	}
}

func TestAMemberCapEndsTheCampaignOnceAndPaysNoMore(t *testing.T) {
	r, name, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	ended := 0
	r.svc.OnEnded(func(_ context.Context, advertiser, _, reason string) error {
		if advertiser == "user:100" && reason == adsv1.EndMembers {
			ended++
		}
		return nil
	})
	l, err := r.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r.hub, User: "user:100", ID: whole, By: "user:100",
		Limits: adsv1.ReportLimits{MaxMembers: 4}})
	if err != nil || l.EndedAt != nil {
		t.Fatalf("limits %+v %v", l, err)
	}
	for _, u := range []int64{4, 5} {
		r.now = r.now.Add(time.Minute)
		r.report(t, name, u, false, r.now)
	}
	r.svc.CloseEnded(ctx)
	r.svc.CloseEnded(ctx)
	rep, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole})
	if err != nil || rep.State != "ended" || rep.EndReason != adsv1.EndMembers || *rep.Joined != 4 || *rep.Remaining.Members != 0 || ended != 1 {
		t.Fatalf("ended: %+v told %d %v", rep, ended, err)
	}
	r.now = r.now.Add(gapDay)
	if got := r.stayed(t, 5); got > 0 {
		t.Fatalf("the person past the cap is paid for %v", got)
	}
	if got := r.stayed(t, 4); got != gapDay+time.Minute {
		t.Fatalf("the one who filled it: %v", got)
	}
	if url := r.url(t, "inst_paid"); url != "" {
		t.Fatalf("still shown: %s", url)
	}
	// someone already counted who comes back stays counted
	r.report(t, name, 2, true, r.now)
	r.now = r.now.Add(time.Hour)
	r.report(t, name, 2, false, r.now)
	if r.count(t, `select count(*) from memberships where user_id = 2 and void_reason = ''`) != 1 {
		t.Fatal("a rejoin after the end voided the person")
	}
}

func TestAnEndTimeAndAViewerCap(t *testing.T) {
	r, name, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	// the database's clock stops showing it, the event's time refuses the join
	end := r.now.Add(time.Hour)
	if _, err := r.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r.hub, ID: whole, By: "op", Limits: adsv1.ReportLimits{EndAt: &end}}); err != nil {
		t.Fatal(err)
	}
	r.now = end.Add(time.Minute)
	r.report(t, name, 9, false, r.now)
	r.svc.CloseEnded(ctx)
	rep, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole})
	if err != nil || rep.EndReason != adsv1.EndTime || *rep.Joined != 3 {
		t.Fatalf("time: %+v %v", rep, err)
	}

	r2, _, id2 := reportRig(t)
	whole2, _ := r2.reportIDs(t, id2)
	l, err := r2.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r2.hub, ID: whole2, By: "op", Limits: adsv1.ReportLimits{MaxViewers: 4}})
	if err != nil || l.EndedAt != nil {
		t.Fatalf("viewers %+v %v", l, err)
	}
	r2.join(t, "inst_paid", linkChat, 50, false)
	rep, err = r2.svc.Report(ctx, adsv1.ReportRequest{Caller: r2.hub, ID: whole2})
	if err != nil || rep.EndReason != adsv1.EndViewers {
		t.Fatalf("viewers: %+v %v", rep, err)
	}
}

func hasCode(err error, code string) bool {
	var f service.Fault
	return errors.As(err, &f) && f.Code == code
}

func TestAPostKeepsWhatWasSentAndStopsAtTheLoss(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	sent := r.now
	for _, q := range []string{
		`insert into publisher_chats (chat_id, kind, title, username, owner, state, can_post, last_seen) values (-900, 'channel', 'News', 'news', 55, 'active', true, $1)`,
		`insert into publisher_posts (campaign_id, chat_id, created_at, expires_at) select id, -900, $1::timestamptz, $1::timestamptz + interval '2 days' from campaigns where chat_id = -500`,
		`update campaigns set creative = '{"text":"as sent"}' where chat_id = -500 and $1::timestamptz is not null`,
		`update publisher_posts set state = 'posted', posted_at = $1, message_id = 12`,
		`update campaigns set creative = '{"text":"edited later"}' where chat_id = -500 and $1::timestamptz is not null`,
	} {
		if _, err := r.store.Pool().Exec(ctx, q, sent); err != nil {
			t.Fatal(q, err)
		}
	}
	whole, _ := r.reportIDs(t, id)
	all, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, ID: whole})
	if err != nil {
		t.Fatal(err)
	}
	var part string
	for _, p := range all.Parts {
		if p.Instance == "chan:-900" {
			part = p.ID
		}
	}
	r.now = sent.Add(3 * time.Hour)
	if _, err := r.store.Pool().Exec(ctx, `update publisher_chats set can_post = false, last_seen = $1`, sent.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	rep, err := r.svc.Report(ctx, adsv1.ReportRequest{Caller: r.hub, User: "user:55", ID: part})
	if err != nil {
		t.Fatal(err)
	}
	p := rep.Post
	if p == nil || p.Text != "as sent" || p.Seconds != 3600 || p.Remaining != 0 || p.Sends != 1 || p.Link != "https://t.me/news/12" {
		t.Fatalf("post %+v", p)
	}
	if rep.Viewers != nil || rep.Unavailable[0] != adsv1.ShowViewers || rep.EndReason != adsv1.EndBotLeft {
		t.Fatalf("report %+v", rep)
	}
}
