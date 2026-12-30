package service_test

import (
	"context"
	"testing"
	"time"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
)

const gapDay = 24 * time.Hour

// gapRig is a linked campaign with one bot's link made, and the name of it.
func gapRig(t *testing.T) (*rig, string) {
	t.Helper()
	r, _, _ := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.svc.MakeLinks(ctx)
	r.url(t, "inst_paid")
	r.svc.Sweep(ctx)
	var name string
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return r, name
}

// lose takes every member-bot out of the chat, at at when the event says so;
// back returns one.
func (r *rig) lose(at time.Time) {
	r.standing.set(linkChat, false)
	r.event(memberv1.StandingChanged{ChatID: linkChat, At: at})
}

func (r *rig) event(e memberv1.StandingChanged) {
	if err := r.svc.StandingEvent(context.Background(), e); err != nil {
		panic(err)
	}
}

func (r *rig) back() {
	r.standing.set(linkChat, true)
	r.event(memberv1.StandingChanged{ChatID: linkChat, Covered: true, At: r.now})
}

// stayed is how long the person's stay counts for money now.
func (r *rig) stayed(t *testing.T, user int64) time.Duration {
	t.Helper()
	dues, err := r.store.Dues(context.Background(), r.now)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dues {
		if d.UserID == user {
			return d.Stayed
		}
	}
	return -1
}

func TestAStayStopsAtValidUntilAndResumesFromTheRecheck(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	for _, u := range []int64{1, 2} {
		r.report(t, name, u, false, start)
		r.member.out[[2]int64{linkChat, u}] = u == 1 // 2 leaves during the gap
	}
	// Shown the button and not a member then: 3 joins during the gap, 4 does not.
	r.join(t, "inst_paid", linkChat, 3, false)
	r.join(t, "inst_paid", linkChat, 4, false)
	r.member.out[[2]int64{linkChat, 3}] = true
	r.member.out[[2]int64{linkChat, 4}] = false

	lost := start.Add(2 * gapDay)
	r.now = lost.Add(time.Minute)
	r.lose(lost)
	// During the gap: valid to the moment of loss, nothing else recorded, and
	// what was earned before it is still paid.
	r.now = lost.Add(3 * gapDay)
	r.join(t, "inst_paid", linkChat, 9, true)
	r.report(t, name, 8, false, r.now)
	if got := r.stayed(t, 1); got != 2*gapDay {
		t.Fatalf("during: %v", got)
	}
	id := int64(r.count(t, `select id from campaigns where chat_id = -500`))
	if g := r.listed(t, id).Gap; g == nil || g.Members != 2 || !g.ValidUntil.Equal(lost) || g.ReturnedAt != nil {
		t.Fatalf("listed gap %+v", g)
	}
	if r.url(t, "inst_paid") != "" {
		t.Fatal("placed during the gap")
	}
	if n := r.count(t, `select count(*) from memberships where user_id in (8, 9)`); n != 0 {
		t.Fatalf("%d recorded during the gap", n)
	}
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	paid := r.count(t, `select paid_minor from memberships where user_id = 1`)
	if paid == 0 {
		t.Fatal("the time before the loss was not paid")
	}
	r.back()
	// Not checked yet: the clock stays stopped.
	r.now = r.now.Add(gapDay)
	if got := r.stayed(t, 1); got != 2*gapDay {
		t.Fatalf("before the recheck: %v", got)
	}
	r.svc.RecheckGaps(ctx)
	checked := r.now
	r.now = checked.Add(5 * gapDay)
	if got := r.stayed(t, 1); got != 7*gapDay {
		t.Fatalf("after: %v", got)
	}
	if got := r.stayed(t, 2); got != 2*gapDay {
		t.Fatalf("left during the gap: %v", got)
	}
	if got := r.stayed(t, 3); got != 5*gapDay {
		t.Fatalf("counted by the recheck: %v", got)
	}
	if r.count(t, `select count(*) from memberships where user_id = 3 and link = 'recheck' and not join_exact`) != 1 ||
		r.count(t, `select count(*) from memberships where user_id = 4 and joined_at is not null`) != 0 {
		t.Fatal("recheck counted the wrong people")
	}
	if r.count(t, `select count(*) from coverage_gaps where rechecked_at is not null and members = 2`) != 1 {
		t.Fatal("gap not closed")
	}
	if g := r.listed(t, id).Gap; g != nil {
		t.Fatalf("still warned after the re-check: %+v", g)
	}
	if r.count(t, `select paid_minor from memberships where user_id = 1`) != paid {
		t.Fatal("paid money changed by the outage")
	}

	// A second gap stops the same clock again, and is counted once.
	lost = r.now
	r.lose(lost)
	r.now = r.now.Add(10 * gapDay)
	r.back()
	r.svc.RecheckGaps(ctx)
	r.now = r.now.Add(gapDay)
	if got := r.stayed(t, 1); got != 8*gapDay {
		t.Fatalf("after two gaps: %v", got)
	}
	if _, err := r.store.Pool().Exec(ctx, `delete from coverage_gaps`); err == nil {
		t.Fatal("a gap was deleted")
	}
}

func TestAGapFoundLateByTheSweepEndsAtTheLastGoodCheck(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	r.report(t, name, 1, false, start)
	r.now = start.Add(gapDay)
	r.svc.Sweep(ctx) // the last check that succeeds
	// The member-bot is gone; a product still counts someone before anyone
	// notices, through a legacy link.
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set legacy_url = 'https://t.me/+before' where chat_id = -500`); err != nil {
		t.Fatal(err)
	}
	r.join(t, "inst_paid", linkChat, 2, true)
	r.now = start.Add(3 * gapDay)
	r.standing.set(linkChat, false)
	r.svc.Sweep(ctx)
	// Never returns.
	r.now = start.Add(30 * gapDay)
	if got := r.stayed(t, 1); got != gapDay {
		t.Fatalf("%v", got)
	}
	if got := r.stayed(t, 2); got != -1 {
		t.Fatalf("a join after valid_until is due: %v", got)
	}
}

// The member-bot's events can reach ads long after they happened, and after
// ads has drawn its own conclusions: the times in them win.
func TestLateEventsFromTheMemberBotCorrectAnEstimatedGap(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	r.report(t, name, 1, false, start)
	r.now = start.Add(gapDay)
	r.svc.Sweep(ctx) // the last check that succeeds
	// ads misses what follows: a join on day 2, the loss on day 3. The sweep
	// finds the chat uncovered on day 4 and can only say "day 1".
	r.now = start.Add(4 * gapDay)
	r.standing.set(linkChat, false)
	r.svc.Sweep(ctx)
	// The queued events arrive, in order, the join twice.
	r.report(t, name, 2, false, start.Add(2*gapDay))
	r.report(t, name, 2, false, start.Add(2*gapDay))
	lost := memberv1.StandingChanged{ChatID: linkChat, At: start.Add(3 * gapDay), RemovedBy: 77, RemovedByName: "Sam"}
	r.event(lost)
	r.event(lost)
	r.now = start.Add(10 * gapDay)
	if got := r.stayed(t, 1); got != 3*gapDay {
		t.Fatalf("to the loss: %v", got)
	}
	if got := r.stayed(t, 2); got != gapDay {
		t.Fatalf("a real join before the loss: %v", got)
	}
	gaps, err := r.store.Gaps(ctx, linkChat)
	if err != nil || len(gaps) != 1 || !gaps[0].ValidUntil.Equal(lost.At) || gaps[0].RemovedBy != 77 || gaps[0].RemovedByName != "Sam" {
		t.Fatalf("gaps %+v %v", gaps, err)
	}
	if n := r.count(t, `select count(*) from membership_stays where void_reason <> ''`); n != 0 {
		t.Fatalf("%d stays void", n)
	}
	// The return is dated by its event, not by when it arrives; a join made
	// after the return, delivered after it, counts.
	back := memberv1.StandingChanged{ChatID: linkChat, Covered: true, At: start.Add(5 * gapDay)}
	r.standing.set(linkChat, true)
	r.event(back)
	r.event(back)
	r.report(t, name, 3, false, start.Add(6*gapDay))
	if got := r.stayed(t, 3); got != 4*gapDay {
		t.Fatalf("after the return: %v", got)
	}
	if gaps, _ = r.store.Gaps(ctx, linkChat); len(gaps) != 1 || !gaps[0].ReturnedAt.Equal(back.At) {
		t.Fatalf("gaps %+v", gaps)
	}
	// An event of a loss and return that ads never saw as it happened.
	r.event(memberv1.StandingChanged{ChatID: linkChat, At: start.Add(7 * gapDay)})
	r.event(memberv1.StandingChanged{ChatID: linkChat, Covered: true, At: start.Add(8 * gapDay)})
	if gaps, _ = r.store.Gaps(ctx, linkChat); len(gaps) != 2 || !gaps[0].ValidUntil.Equal(start.Add(7*gapDay)) || !gaps[0].ReturnedAt.Equal(start.Add(8*gapDay)) {
		t.Fatalf("gaps %+v", gaps)
	}
}

// Someone voided by an outage and counted again by the re-check has two stays:
// the void one, marked, and the one that counts.
func TestAStayCountedAfterARecheckIsItsOwnRow(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	r.now = start.Add(gapDay)
	r.svc.Sweep(ctx)
	r.report(t, name, 1, false, start) // counted
	r.join(t, "inst_paid", linkChat, 3, false)
	lost := start.Add(2 * gapDay)
	r.now = lost.Add(time.Hour)
	r.lose(lost)
	if _, err := r.store.Pool().Exec(ctx, `
		update memberships set joined_at = $1, void_reason = 'outage' where user_id = 3`, lost.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.member.out[[2]int64{linkChat, 1}] = true
	r.member.out[[2]int64{linkChat, 3}] = true
	r.now = lost.Add(gapDay)
	r.back()
	r.svc.RecheckGaps(ctx)
	if r.count(t, `select count(*) from membership_stays where user_id = 3 and void_reason = 'outage' and left_at is not null`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 3 and void_reason = '' and left_at is null and joined_at = $1`, r.now) != 1 {
		t.Fatal("the stays do not tell what happened")
	}
}

// voidedByAnEarlierGap is a chat whose first gap voided user 2's join, the
// re-check did not find them, and a second gap, by estimate, opened on day 10.
func voidedByAnEarlierGap(t *testing.T) (*rig, string, time.Time) {
	t.Helper()
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	r.report(t, name, 1, false, start)
	r.member.out[[2]int64{linkChat, 1}] = true
	r.member.out[[2]int64{linkChat, 2}] = false
	r.now = start.Add(2 * gapDay)
	r.report(t, name, 2, false, r.now)
	r.lose(start.Add(gapDay)) // heard late: user 2's join is void
	r.now = start.Add(3 * gapDay)
	r.back()
	r.svc.RecheckGaps(ctx)
	r.now = start.Add(5 * gapDay)
	r.svc.Sweep(ctx)
	r.now = start.Add(10 * gapDay)
	r.standing.set(linkChat, false)
	r.svc.Sweep(ctx)
	if r.count(t, `select count(*) from coverage_gaps`) != 2 {
		t.Fatal("want two gaps")
	}
	return r, name, start
}

func (r *rig) stillVoid(t *testing.T) {
	t.Helper()
	if r.count(t, `select count(*) from memberships where user_id = 2 and void_reason = 'outage'`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 2 and void_reason = ''`) != 0 {
		t.Fatal("a join voided by an earlier gap counts again")
	}
	if got := r.stayed(t, 2); got != -1 {
		t.Fatalf("and is due: %v", got)
	}
}

func TestAJoinSeenInALaterGapDoesNotCountWhatAnEarlierOneVoided(t *testing.T) {
	r, name, start := voidedByAnEarlierGap(t)
	r.report(t, name, 3, false, start.Add(6*gapDay)) // ProvenSeen
	r.stillVoid(t)
}

func TestALaterTimeOfLossDoesNotCountWhatAnEarlierGapVoided(t *testing.T) {
	r, _, start := voidedByAnEarlierGap(t)
	r.lose(start.Add(6 * gapDay)) // Lost, later than the estimate
	r.stillVoid(t)
}

// lostAndBack is a stay of user 1 since start, a gap from day 2 to day 4, and
// then, before the re-check, a product check on day 4 that finds them out.
func lostAndBack(t *testing.T) (*rig, time.Time) {
	t.Helper()
	r, name := gapRig(t)
	start := r.now
	r.report(t, name, 1, false, start)
	r.now = start.Add(2 * gapDay)
	r.lose(r.now)
	r.now = start.Add(4 * gapDay)
	r.back()
	r.now = r.now.Add(time.Hour)
	r.join(t, "inst_paid", linkChat, 1, false)
	r.now = r.now.Add(time.Hour)
	return r, start
}

// memberships and membership_stays must tell the same story after the re-check.
func TestARecheckDatesAnAlreadyRecordedLeaveInBothTables(t *testing.T) {
	r, start := lostAndBack(t)
	r.member.out[[2]int64{linkChat, 1}] = false
	r.svc.RecheckGaps(context.Background())
	lost := start.Add(2 * gapDay)
	for _, table := range []string{"memberships", "membership_stays"} {
		if r.count(t, `select count(*) from `+table+` where user_id = 1 and left_at = $1`, lost) != 1 {
			t.Fatalf("%s does not end at the loss", table)
		}
	}
}

func TestSomeoneRecordedAsGoneButInsideAtTheRecheckStaysIn(t *testing.T) {
	r, start := lostAndBack(t)
	r.member.out[[2]int64{linkChat, 1}] = true
	r.svc.RecheckGaps(context.Background())
	checked := r.now
	r.now = checked.Add(3 * gapDay)
	if r.count(t, `select count(*) from memberships where user_id = 1 and left_at is null`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 1 and left_at is null and joined_at = $1`, checked) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 1`) != 2 {
		t.Fatal("not recorded as inside again")
	}
	// two days before the loss and three since the re-check
	if got := r.stayed(t, 1); got != checked.Sub(start)-(checked.Sub(start)-2*gapDay)+3*gapDay {
		t.Fatalf("%v", got)
	}
}

// Two gaps, the second before anyone was re-checked after the first: each
// minute is taken off once.
func TestTwoGapsNeverCountOrSubtractTheSameTimeTwice(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	day := func(n int) time.Time { return start.Add(time.Duration(n) * gapDay) }
	r.report(t, name, 1, false, start)
	r.join(t, "inst_paid", linkChat, 5, false) // shown, not a member
	r.member.out[[2]int64{linkChat, 1}] = true
	r.member.out[[2]int64{linkChat, 5}] = true
	r.now = day(2)
	r.lose(r.now)
	r.now = day(4)
	r.back()
	// Joins through the link after the return, before the re-check: from then.
	r.report(t, name, 5, false, day(4))
	r.now = day(5)
	if got := r.stayed(t, 5); got != gapDay {
		t.Fatalf("seen joining after the return: %v", got)
	}
	// The second loss, before the re-check ran: day 2 to 7 is unseen for user 1.
	r.now = day(6)
	r.lose(r.now)
	r.now = day(7)
	r.back()
	r.now = day(9)
	if got := r.stayed(t, 1); got != 2*gapDay {
		t.Fatalf("waiting for both re-checks: %v", got)
	}
	r.svc.RecheckGaps(ctx)
	r.svc.RecheckGaps(ctx)
	r.now = day(10)
	if got := r.stayed(t, 1); got != 3*gapDay {
		t.Fatalf("after both: %v", got)
	}
	// An estimate older than the last return cannot reach back over it.
	if _, err := r.store.OpenGap(ctx, linkChat, day(3), r.now); err != nil {
		t.Fatal(err)
	}
	gaps, err := r.store.Gaps(ctx, linkChat)
	if err != nil || len(gaps) != 3 || !gaps[0].ValidUntil.Equal(day(7)) {
		t.Fatalf("%+v %v", gaps, err)
	}
}

// A join voided by an outage never counted: the same person joining through
// the link after the return counts, from then, in a stay of its own.
func TestAGenuineJoinAfterAVoidedOneCounts(t *testing.T) {
	r, name, start := voidedByAnEarlierGap(t)
	r.now = start.Add(11 * gapDay)
	r.back()
	joined := r.now
	r.report(t, name, 2, false, joined)
	r.now = joined.Add(2 * gapDay)
	if got := r.stayed(t, 2); got != 2*gapDay {
		t.Fatalf("%v", got)
	}
	if r.count(t, `select count(*) from membership_stays where user_id = 2 and void_reason = 'outage' and left_at is not null`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 2 and void_reason = '' and joined_at = $1`, joined) != 1 {
		t.Fatal("stays")
	}
}

// Time away is not paid: a rejoin goes on from the time already stayed.
func TestOnlyTheTimeInsideIsPaidAcrossARejoin(t *testing.T) {
	r, name := gapRig(t)
	start := r.now
	day := func(n int) time.Time { return start.Add(time.Duration(n) * gapDay) }
	r.report(t, name, 1, false, start)
	r.report(t, name, 1, true, day(2))
	r.now = day(3)
	if got := r.stayed(t, 1); got != 2*gapDay {
		t.Fatalf("left: %v", got)
	}
	r.report(t, name, 1, false, day(3))
	r.now = day(4)
	if got := r.stayed(t, 1); got != 3*gapDay {
		t.Fatalf("back after a day: %v", got)
	}
	r.report(t, name, 1, true, day(4))
	r.report(t, name, 1, false, day(40)) // a long absence
	r.now = day(41)
	if got := r.stayed(t, 1); got != 4*gapDay {
		t.Fatalf("back after 36 days: %v", got)
	}
	if r.count(t, `select count(*) from memberships where user_id = 1`) != 1 {
		t.Fatal("counted twice")
	}
}

// A rejoin through another bot's link is not a second join: the time goes on
// where the person was counted.
func TestARejoinThroughAnotherBotGoesOnWhereCounted(t *testing.T) {
	r, l, _ := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(time.Minute)
	r.svc.MakeLinks(ctx)
	r.url(t, "inst_paid")
	r.svc.Sweep(ctx)
	names := map[string]string{}
	rows, err := r.store.Pool().Query(ctx, `select instance, 'bot:' || campaign_id || ':' || id from campaign_links`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var i, n string
		if err := rows.Scan(&i, &n); err != nil {
			t.Fatal(err)
		}
		names[i] = n
	}
	if l.calls() != 2 || len(names) != 2 {
		t.Fatal(names)
	}
	start := r.now
	r.report(t, names["inst_paid"], 1, false, start)
	r.report(t, names["inst_paid"], 1, true, start.Add(gapDay))
	r.report(t, names["inst_free"], 1, false, start.Add(5*gapDay))
	r.now = start.Add(6 * gapDay)
	if got := r.stayed(t, 1); got != 2*gapDay {
		t.Fatalf("%v", got)
	}
	if r.count(t, `select count(*) from memberships where user_id = 1 and joined_at is not null`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 1`) != 2 {
		t.Fatal("a second join")
	}
}

// Found gone by the re-check, back later: the gap and the absence are both out.
func TestGoneAtTheRecheckThenBack(t *testing.T) {
	r, name := gapRig(t)
	start := r.now
	day := func(n int) time.Time { return start.Add(time.Duration(n) * gapDay) }
	r.report(t, name, 1, false, start)
	r.member.out[[2]int64{linkChat, 1}] = false
	r.now = day(2)
	r.lose(r.now)
	r.now = day(4)
	r.back()
	r.svc.RecheckGaps(context.Background())
	r.report(t, name, 1, false, day(9))
	r.now = day(10)
	if got := r.stayed(t, 1); got != 3*gapDay {
		t.Fatalf("%v", got)
	}
}

// Two gaps and an absence between them.
func TestTwoGapsAndAnAbsence(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	day := func(n int) time.Time { return start.Add(time.Duration(n) * gapDay) }
	r.report(t, name, 1, false, start)
	r.member.out[[2]int64{linkChat, 1}] = true
	outage := func(from, to int) {
		r.now = day(from)
		r.lose(r.now)
		r.now = day(to)
		r.back()
		r.svc.RecheckGaps(ctx)
	}
	outage(2, 3)
	r.report(t, name, 1, true, day(5))
	r.report(t, name, 1, false, day(8))
	outage(10, 12)
	r.now = day(13)
	// 0–2, 3–5, 8–10, 12–13
	if got := r.stayed(t, 1); got != 7*gapDay {
		t.Fatalf("%v", got)
	}
}

// What was paid stays paid when the time turns out to be less: the next
// payment is only the difference, when there is one.
func TestLessTimeThanWasPaidTakesNothingBack(t *testing.T) {
	r, name := gapRig(t)
	ctx := context.Background()
	start := r.now
	day := func(n int) time.Time { return start.Add(time.Duration(n) * gapDay) }
	r.report(t, name, 1, false, start)
	r.member.out[[2]int64{linkChat, 1}] = true
	r.now = day(8)
	r.svc.Sweep(ctx)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	paid := r.count(t, `select paid_minor from memberships where user_id = 1`)
	if paid == 0 {
		t.Fatal("nothing paid")
	}
	// Heard late: the bot was gone since the first hour.
	r.lose(start.Add(time.Hour))
	r.now = day(9)
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.PaidMinor != 0 || r.count(t, `select paid_minor from memberships where user_id = 1`) != paid {
		t.Fatalf("%+v %v", rep, err)
	}
}
