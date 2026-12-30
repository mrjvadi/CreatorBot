package forcejoin_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mrjvadi/products/kit/forcejoin"
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/membership"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
	"github.com/mrjvadi/products/kit/runreport"
)

func TestARunFollowsItsLock(t *testing.T) {
	ctx := context.Background()
	sql := schemaSQL + fmt.Sprintf(runreport.Schema, "fjtest_current_instance()", "fjtest_app") + runreport.SchemaLoss
	db := testdb.New(t, testdb.Spec{Product: "fjtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "fjtest_app",
		FS: fstest.MapFS{"0001_locks.sql": {Data: []byte(sql)}}})
	p := pool(t, db, "inst_A")
	locks := open(t, p)
	runs := runreport.NewStore(p, nil)
	var told []string
	m := &members{v: map[int64]membership.Verdict{-1: membership.Out}}
	x := &forcejoin.Reports{Runs: runs, Recorder: runreport.NewRecorder(runs, nil), Repo: locks, Members: m,
		Verifier: forcejoin.Verifier{API: api{}}, Notify: func(_ context.Context, say forcejoin.Notice) { told = append(told, say(lang.Kit().Printer("fa"))) }}
	runs.Ended = x.Ended
	recCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go x.Recorder.Run(recCtx)
	e, err := forcejoin.New(forcejoin.Config{Members: m, Observe: x.Observe})
	if err != nil {
		t.Fatal(err)
	}
	old, err := locks.Add(ctx, forcejoin.Lock{ChatID: -1, Title: "Chan", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	subject := forcejoin.Subject(old.ID)
	run, err := runs.Live(ctx, subject)
	if err != nil || run.Label != "Chan" || run.StartedAt.After(run.CountedFrom) {
		t.Fatal(run, err)
	}
	if _, err := runs.SetLimits(ctx, subject, runreport.Limits{MaxMembers: 1}); err != nil {
		t.Fatal(err)
	}
	check := func() forcejoin.Result {
		ls, _ := locks.Locks(ctx)
		return e.Check(ctx, user, forcejoin.Items(ls), forcejoin.CheckOptions{})
	}
	if check().Open() {
		t.Fatal("open")
	}
	m.v[-1] = membership.In
	if !check().Open() {
		t.Fatal("closed")
	}
	x.Recorder.Flush(ctx)
	ls, _ := locks.Locks(ctx)
	if ls[0].Active || len(told) != 1 || !strings.Contains(told[0], run.ID) {
		t.Fatal("the member cap switches the lock off once", ls[0].Active, told)
	}
	if err := x.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	// switching it on again is a new run; losing the chat is one notice
	on := true
	tracked := x.Track(locks)
	if _, err := tracked.Patch(ctx, old.ID, forcejoin.Patch{Active: &on}); err != nil {
		t.Fatal(err)
	}
	next, err := runs.Live(ctx, subject)
	if err != nil || next.ID == run.ID {
		t.Fatal(next, err)
	}
	x.Cover(ctx, -1, false, time.Now(), 9)
	x.Cover(ctx, -1, false, time.Now(), 9)
	if len(told) != 2 {
		t.Fatal(told)
	}
	x.Sweep(ctx) // the fake says the bot is an admin again
	x.Tick(ctx)
	gaps, err := runs.Gaps(ctx, next.ID)
	if err != nil || len(gaps) != 1 || gaps[0].ClosedAt == nil {
		t.Fatal(gaps, err)
	}
	// a day and more without a good check is our own outage: one notice, then
	// the re-check
	if _, err := p.Exec(ctx, "update report_runs set last_ok_at = now() - interval '30 hours' where id = $1", next.ID); err != nil {
		t.Fatal(err)
	}
	x.Missed(ctx)
	x.Missed(ctx)
	x.Tick(ctx)
	gaps, err = runs.Gaps(ctx, next.ID)
	if err != nil || len(gaps) != 2 || gaps[1].ClosedAt == nil || time.Since(gaps[1].ValidUntil) < 29*time.Hour || len(told) != 3 {
		t.Fatal(gaps, told, err)
	}
	if err := tracked.Delete(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := runs.Run(ctx, next.ID); err != nil || got.EndReason != runreport.EndRemoved {
		t.Fatal("a deleted lock keeps its report", got, err)
	}
}
