package runreport_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/products/kit/runreport"
)

func TestReportsFromOtherBotsCountOnceHoweverOftenTheyAreTold(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "a")
	run := r.start("ad:1")
	at := r.tick(0)
	left := r.tick(0).Add(60e9)
	for range 2 {
		r.must(r.s.Seen(ctx, "ad:1", 5, at))
		r.must(r.s.PutStay(ctx, "ad:1", runreport.StayRecord{User: 5, Joined: at, Source: runreport.SourceLink}))
		r.must(r.s.PutStay(ctx, "ad:1", runreport.StayRecord{User: 6, Joined: at, Left: &left, Source: runreport.SourceLink}))
		r.must(r.s.PutStay(ctx, "ad:none", runreport.StayRecord{User: 6, Joined: at, Source: runreport.SourceLink}))
	}
	got := r.report(run.ID)
	if *got.Viewers != 1 || *got.StillIn != 1 || *got.Left != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestArrivingAndLeavingByPrefix(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "a")
	run := r.start("link:-1:p1b1")
	other := r.start("link:-2:p1b1")
	for range 2 {
		r.must(r.s.Arrive(ctx, "link:-1:p1b1", 5, runreport.SourceLink, r.tick(0)))
		r.must(r.s.Arrive(ctx, "link:-2:p1b1", 5, runreport.SourceLink, r.tick(0)))
	}
	r.must(r.s.LeaveAll(ctx, "link:-1:", 5, false, r.tick(60e9)))
	if got := r.report(run.ID); *got.Joined != 1 || *got.StillIn != 0 {
		t.Fatalf("%+v", got)
	}
	if got := r.report(other.ID); *got.StillIn != 1 {
		t.Fatalf("a leave of one channel closed another: %+v", got)
	}
}
