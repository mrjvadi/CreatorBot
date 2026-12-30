package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
)

// limit saves the campaign's limits through its report.
func (r *rig) limit(t *testing.T, id string, l adsv1.ReportLimits) adsv1.ReportLimits {
	t.Helper()
	out, err := r.svc.SaveReportLimits(context.Background(), adsv1.SaveReportLimits{Caller: r.hub, ID: id, By: "op", Limits: l})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (r *rig) readReport(t *testing.T, id string) adsv1.Report {
	t.Helper()
	rep, err := r.svc.Report(context.Background(), adsv1.ReportRequest{Caller: r.hub, ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// counted is whether the person's join counts.
func (r *rig) counted(t *testing.T, user int64) bool {
	t.Helper()
	return r.count(t, `select count(*) from memberships where chat_id = $1 and user_id = $2 and joined_at is not null and void_reason = ''`, linkChat, user) > 0
}

// joins reports each person's join a minute after the one before.
func (r *rig) joins(t *testing.T, name string, users ...int64) {
	t.Helper()
	for _, u := range users {
		r.now = r.now.Add(time.Minute)
		r.report(t, name, u, false, r.now)
	}
}

func TestAnEndedCampaignStartsAgainAsANewRun(t *testing.T) {
	r, name, id := reportRig(t)
	ctx := context.Background()
	first, firstPart := r.reportIDs(t, id)
	r.limit(t, first, adsv1.ReportLimits{MaxMembers: 4})
	r.joins(t, name, 4, 5)
	r.svc.CloseEnded(ctx)
	if r.url(t, "inst_paid") != "" || !r.counted(t, 4) || r.counted(t, 5) {
		t.Fatal("the first run did not end at four")
	}
	endedAt := r.readReport(t, first).Times.EndedAt

	r.now = r.now.Add(gapDay)
	out := r.limit(t, first, adsv1.ReportLimits{MaxMembers: 2})
	if out.ReportID == "" || out.ReportID == first || out.EndedAt != nil {
		t.Fatalf("restart: %+v", out)
	}
	started := r.now
	if r.url(t, "inst_paid") == "" {
		t.Fatal("not shown again")
	}
	next := r.readReport(t, out.ReportID)
	if next.Run != 2 || next.Closed || next.State != "running" || *next.Joined != 0 || *next.Viewers != 0 ||
		*next.Remaining.Members != 2 || !next.Times.StartedAt.Equal(started) || len(next.Chart) != 0 {
		t.Fatalf("new run: %+v", next)
	}

	// someone counted before is no new member; someone turned away may join
	// again; the new cap counts from the new start
	r.joins(t, name, 1)
	r.report(t, name, 5, true, r.now)
	r.joins(t, name, 5, 6, 7)
	if !r.counted(t, 5) || !r.counted(t, 6) || r.counted(t, 7) {
		t.Fatal("the second run's cap")
	}
	r.svc.CloseEnded(ctx)
	next = r.readReport(t, out.ReportID)
	if next.State != "ended" || next.EndReason != adsv1.EndMembers || *next.Joined != 2 || *next.StillIn != 2 {
		t.Fatalf("second run ended: %+v", next)
	}
	old := r.readReport(t, first)
	if old.Run != 1 || !old.Closed || old.State != "ended" || *old.Joined != 4 || *old.StillIn != 4 || !old.Times.EndedAt.Equal(*endedAt) {
		t.Fatalf("old run: %+v", old)
	}
	if part := r.readReport(t, firstPart); part.Run != 1 || *part.Joined != 4 {
		t.Fatalf("old part: %+v", part)
	}
	var sum int
	for _, d := range old.Chart {
		sum += d.Joined
	}
	if sum != 4 {
		t.Fatalf("old chart: %+v", old.Chart)
	}
	people, err := r.svc.ReportUsers(ctx, adsv1.ReportUsersRequest{Caller: r.hub, ID: first, All: true})
	if err != nil || people.Total != 4 {
		t.Fatalf("old people: %+v %v", people, err)
	}
	people, err = r.svc.ReportUsers(ctx, adsv1.ReportUsersRequest{Caller: r.hub, ID: out.ReportID, All: true})
	if err != nil || people.Total != 3 { // 5 (turned away in the first run), 6 and 7
		t.Fatalf("new people: %+v %v", people, err)
	}
	if _, err := r.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r.hub, ID: first, By: "op"}); !hasCode(err, service.CodeFailedPrecondition) {
		t.Fatalf("a closed run took limits: %v", err)
	}
	// payment is per person over the campaign's life: one row each, still running
	r.now = r.now.Add(gapDay)
	if r.stayed(t, 2) < 2*gapDay || r.count(t, `select count(*) from memberships where user_id = 1`) != 1 {
		t.Fatal("the first run's members stopped being paid, or were counted twice")
	}

	// without budget it cannot start again
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set budget_minor = spent_minor + refunded_minor where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.SaveReportLimits(ctx, adsv1.SaveReportLimits{Caller: r.hub, ID: out.ReportID, By: "op"}); !hasCode(err, service.CodeFailedPrecondition) {
		t.Fatalf("started again without budget: %v", err)
	}
}

func TestARestartCountsViewersFromItsStart(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	first, _ := r.reportIDs(t, id)
	r.limit(t, first, adsv1.ReportLimits{MaxViewers: 3})
	r.now = r.now.Add(time.Hour)
	next := r.limit(t, first, adsv1.ReportLimits{MaxViewers: 2}).ReportID
	r.join(t, "inst_paid", linkChat, 1, false) // shown in the first run too
	r.join(t, "inst_paid", linkChat, 1, false)
	rep := r.readReport(t, next)
	if rep.State != "running" || *rep.Viewers != 1 || *r.readReport(t, first).Viewers != 3 {
		t.Fatalf("one viewer: %+v", rep)
	}
	r.join(t, "inst_paid", linkChat, 50, false)
	r.svc.CloseEnded(ctx)
	if rep = r.readReport(t, next); rep.EndReason != adsv1.EndViewers || *rep.Viewers != 2 {
		t.Fatalf("two viewers: %+v", rep)
	}

	v := setup(t)
	c := v.viewCampaign(t, "user:50", "k", 100_000, 1_000_000, nil)
	v.slots(t, "inst_paid", 0)
	v.view(t, "inst_paid", c.ID, 1)
	list, err := v.svc.Reports(ctx, adsv1.ReportsRequest{Caller: v.hub})
	if err != nil {
		t.Fatal(err)
	}
	one := list.Items[0].ID
	v.limit(t, one, adsv1.ReportLimits{MaxViewers: 1})
	v.now = v.now.Add(time.Hour)
	two := v.limit(t, one, adsv1.ReportLimits{MaxViewers: 1}).ReportID
	if v.view(t, "inst_paid", c.ID, 1) || !v.view(t, "inst_paid", c.ID, 2) || v.view(t, "inst_paid", c.ID, 3) {
		t.Fatal("the second run's viewers")
	}
	if *v.readReport(t, one).Viewers != 1 || *v.readReport(t, two).Viewers != 1 {
		t.Fatal("figures by run")
	}
}

// ── every way a row can become counted ─────────────────────────────────────

// voided joins 1..3, then loses the chat and hears of 4, 5 and 6 joining
// after: they are written while it is out of sight by voiding them.
func voided(t *testing.T) (*rig, string, int64, time.Time) {
	t.Helper()
	r, name, id := reportRig(t)
	seen := r.now
	r.joins(t, name, 4, 5, 6)
	r.now = r.now.Add(time.Hour)
	r.lose(seen.Add(time.Second))
	if r.counted(t, 4) || r.counted(t, 6) {
		t.Fatal("not voided")
	}
	return r, name, id, seen
}

func TestARestoreTakesPlacesOldestFirst(t *testing.T) {
	r, _, id, _ := voided(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	r.limit(t, whole, adsv1.ReportLimits{MaxMembers: 5})
	// the loss turns out to be later: all three are seen after all
	if _, err := r.store.Lost(ctx, linkChat, r.now.Add(-time.Minute), r.now, 0, ""); err != nil {
		t.Fatal(err)
	}
	if !r.counted(t, 4) || !r.counted(t, 5) || r.counted(t, 6) {
		t.Fatal("the cap of five on a restore")
	}
	if r.count(t, `select count(*) from membership_stays where user_id = 6 and void_reason = ''`) != 0 || r.stayed(t, 6) > 0 {
		t.Fatal("the stay of the one over the cap counts")
	}
	if rep := r.readReport(t, whole); rep.EndReason != adsv1.EndMembers || *rep.Joined != 5 {
		t.Fatalf("%+v", rep)
	}
}

func TestAJoinBeforeTheEndStillCountsWhenRestored(t *testing.T) {
	r, _, id, seen := voided(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	// it ended at a time between 4's and 5's joins
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set ended_at = $2, ended_reason = 'time', end_at = $2 where id = $1`,
		id, seen.Add(90*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Lost(ctx, linkChat, r.now.Add(-time.Minute), r.now, 0, ""); err != nil {
		t.Fatal(err)
	}
	if !r.counted(t, 4) || r.counted(t, 5) || r.counted(t, 6) || *r.readReport(t, whole).Joined != 4 {
		t.Fatal("only the join before the end counts")
	}
}

func TestARecheckAndALaterJoinObeyTheCap(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	id := int64(r.count(t, `select id from campaigns where chat_id = $1`, linkChat))
	r.joins(t, name, 1, 2)
	r.join(t, "inst_paid", linkChat, 7, false) // shown the button only
	r.now = r.now.Add(time.Minute)
	lostAt := r.now
	r.now = r.now.Add(time.Minute)
	r.report(t, name, 4, false, r.now)
	r.lose(lostAt)
	whole, _ := r.reportIDs(t, id)
	r.limit(t, whole, adsv1.ReportLimits{MaxMembers: 2})
	r.svc.CloseEnded(ctx)
	r.member.out[[2]int64{linkChat, 7}] = false
	r.member.out[[2]int64{linkChat, 4}] = false
	r.now = r.now.Add(time.Hour)
	r.back()
	r.svc.RecheckGaps(ctx)
	if r.counted(t, 7) || r.counted(t, 4) {
		t.Fatal("a recheck counted someone into a full campaign")
	}
	// the same person, voided by the outage, reports a join again
	r.joins(t, name, 4)
	if r.counted(t, 4) {
		t.Fatal("a fresh join of a voided row passed a full campaign")
	}
	// with room, it counts
	r.limit(t, whole, adsv1.ReportLimits{MaxMembers: 1})
	r.report(t, name, 4, true, r.now)
	r.joins(t, name, 4)
	if !r.counted(t, 4) {
		t.Fatal("a join with room after a restart did not count")
	}
}

func TestTwoJoinsAtOnceCannotBothTakeTheLastPlace(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	r.limit(t, whole, adsv1.ReportLimits{MaxMembers: 4})
	insert := `insert into memberships (instance, chat_id, user_id, kind, joined_at, first_seen) values ('inst_paid', $1, $2, 'granted', $3, $3)`
	a, err := r.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Rollback(ctx)
	if _, err := a.Exec(ctx, insert, linkChat, 40, r.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.store.Pool().Exec(ctx, insert, linkChat, 41, r.now.Add(time.Minute))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the second join did not wait for the first: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := a.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !r.counted(t, 40) || r.counted(t, 41) || r.count(t, `select count(*) from campaigns where id = $1 and ended_reason = 'members'`, id) != 1 {
		t.Fatal("both, or neither, took the last place")
	}
}

func TestAnEndNoticeThatFailedIsSentAgain(t *testing.T) {
	r, _, id := reportRig(t)
	ctx := context.Background()
	whole, _ := r.reportIDs(t, id)
	tries, fail := 0, true
	r.svc.OnEnded(func(context.Context, string, string, string) error {
		tries++
		if fail {
			return errors.New("telegram is down")
		}
		return nil
	})
	r.limit(t, whole, adsv1.ReportLimits{MaxMembers: 3}) // full at once
	r.svc.CloseEnded(ctx)
	if tries != 1 {
		t.Fatalf("a claimed notice was sent %d times", tries)
	}
	r.now = r.now.Add(16 * time.Minute)
	fail = false
	r.svc.CloseEnded(ctx)
	r.now = r.now.Add(16 * time.Minute)
	r.svc.CloseEnded(ctx)
	if tries != 2 || r.count(t, `select count(*) from campaigns where id = $1 and ended_told`, id) != 1 {
		t.Fatalf("tries %d", tries)
	}
}

// A re-check of someone a restore is about to count again takes its locks in
// the restore's order, so the two cannot deadlock.
func TestARecheckWaitsForARestoreInsteadOfDeadlocking(t *testing.T) {
	r, _, id, _ := voided(t)
	ctx := context.Background()
	gap := int64(r.count(t, `select id from coverage_gaps where chat_id = $1`, linkChat))
	var instance string
	if err := r.store.Pool().QueryRow(ctx, `select instance from memberships where chat_id = $1 and user_id = 4`, linkChat).Scan(&instance); err != nil {
		t.Fatal(err)
	}
	// what countAfterAll holds: the gap, then the campaign
	tx, err := r.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		`select 1 from coverage_gaps where id = ` + fmt.Sprint(gap) + ` for update`,
		`select 1 from campaigns where id = ` + fmt.Sprint(id) + ` for update`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- r.store.ApplyRecheck(ctx, store.Recheck{Gap: gap, Instance: instance, ChatID: linkChat, UserID: 4}, true, r.now, r.now)
	}()
	time.Sleep(500 * time.Millisecond)
	if _, err := tx.Exec(ctx, `update memberships set void_reason = '' where instance = $1 and chat_id = $2 and user_id = 4`, instance, linkChat); err != nil {
		t.Fatalf("the restore: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("the re-check: %v", err)
	}
}
