package runreport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
	"github.com/mrjvadi/products/kit/runreport"
)

const prelude = `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'rrtest_app') then create role rrtest_app nologin; end if;
end $$;
create or replace function rrtest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('rrtest.instance', true), '') $$;
`

func newDB(t *testing.T) testdb.DB {
	sql := prelude + fmt.Sprintf(runreport.Schema, "rrtest_current_instance()", "rrtest_app") + runreport.SchemaLoss
	return testdb.New(t, testdb.Spec{Product: "rrtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "rrtest_app",
		FS: fstest.MapFS{"0001_runs.sql": {Data: []byte(sql)}}})
}

type rig struct {
	t     *testing.T
	s     *runreport.Store
	pool  *pgxpool.Pool
	mu    sync.Mutex
	now   time.Time
	ended []runreport.Run
}

func open(t *testing.T, db testdb.DB, inst string) *rig {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "rrtest.instance", IdentityFunc: "rrtest_current_instance()", ID: inst, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r := &rig{t: t, pool: pool, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	r.s = runreport.NewStore(pool, func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now })
	r.s.Ended = func(_ context.Context, run runreport.Run) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.ended = append(r.ended, run)
	}
	return r
}

func (r *rig) tick(d time.Duration) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = r.now.Add(d)
	return r.now
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) start(subject string) runreport.Run {
	r.t.Helper()
	run, err := r.s.Ensure(context.Background(), subject, "کانال", "-100", time.Time{})
	r.must(err)
	return run
}

// join is a person who sees the button and then joins.
func (r *rig) join(subject string, user int64) {
	r.t.Helper()
	ctx := context.Background()
	r.must(r.s.View(ctx, subject, user, true, r.tick(time.Second)))
	r.must(r.s.Join(ctx, subject, user, runreport.SourceCheck, r.tick(time.Second)))
}

func (r *rig) report(id string) runreport.Report {
	r.t.Helper()
	out, err := r.s.Report(context.Background(), id, runreport.VisibleFrom(nil), runreport.Metrics{})
	r.must(err)
	return out
}

func TestOnlyWhoSawTheButtonCountsAndReturnsAreNewRows(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	r.must(r.s.Join(ctx, "lock:1", 5, runreport.SourceLink, r.tick(time.Second))) // never saw it
	r.must(r.s.View(ctx, "lock:1", 6, false, r.tick(time.Second)))                // already a member
	r.must(r.s.Join(ctx, "lock:1", 6, runreport.SourceCheck, r.tick(time.Second)))
	r.join("lock:1", 7)
	r.join("lock:1", 7)
	r.must(r.s.Leave(ctx, "lock:1", 7, false, r.tick(time.Hour)))
	got := r.report(run.ID)
	if *got.Joined != 1 || *got.StillIn != 0 || *got.Left != 1 || *got.Viewers != 2 || *got.Shows != 3 {
		t.Fatal(*got.Joined, *got.StillIn, *got.Left, *got.Viewers, *got.Shows)
	}
	r.join("lock:1", 7)
	got = r.report(run.ID)
	stays, total, err := r.s.Stays(ctx, run.ID, runreport.VisibleFrom(nil), 0, 10, 0)
	r.must(err)
	if *got.Joined != 1 || *got.StillIn != 1 || *got.Left != 0 || total != 2 || !stays[0].In || *stays[1].Seconds < 3600 {
		t.Fatal(*got.Joined, *got.StillIn, *got.Left, total, stays)
	}
	if len(got.Chart) == 0 || got.Chart[0].Joined != 2 || got.Chart[0].Left != 1 {
		t.Fatal(got.Chart)
	}
}

func TestACapEndsARunExactlyOnceUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	_, err := r.s.SetLimits(ctx, "lock:1", runreport.Limits{MaxMembers: 5})
	r.must(err)
	for u := int64(1); u <= 20; u++ {
		r.must(r.s.View(ctx, "lock:1", u, true, r.tick(time.Second)))
	}
	at := r.tick(time.Second)
	var wg sync.WaitGroup
	for u := int64(1); u <= 20; u++ {
		wg.Add(2)
		for range 2 {
			go func() { defer wg.Done(); _ = r.s.Join(ctx, "lock:1", u, runreport.SourceCheck, at) }()
		}
	}
	wg.Wait()
	got := r.report(run.ID)
	if len(r.ended) != 1 || got.State != runreport.StateEnded || got.EndReason != runreport.EndMembers {
		t.Fatal(len(r.ended), got.State, got.EndReason)
	}
	// joins that were in flight may land before the close; none after it
	n := *got.Joined
	r.join("lock:1", 99)
	if after := r.report(run.ID); n < 5 || *after.Joined != n {
		t.Fatal(n, *after.Joined)
	}
}

func TestViewerCapTimeWindowAndRestart(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	first := r.start("lock:1")
	end := r.now.Add(time.Hour)
	_, err := r.s.SetLimits(ctx, "lock:1", runreport.Limits{MaxViewers: 2, EndAt: &end})
	r.must(err)
	r.must(r.s.View(ctx, "lock:1", 1, true, r.tick(time.Second)))
	r.must(r.s.View(ctx, "lock:1", 1, true, r.tick(time.Second)))
	if len(r.ended) != 0 {
		t.Fatal("the cap is on people, not on showings")
	}
	r.must(r.s.View(ctx, "lock:1", 2, true, r.tick(time.Second)))
	if len(r.ended) != 1 || r.ended[0].EndReason != runreport.EndViewers {
		t.Fatal(r.ended)
	}
	second, err := r.s.Restart(ctx, "lock:1")
	r.must(err)
	if second.ID == first.ID || second.Limits.MaxViewers != 2 || second.Viewers != 0 || second.Limits.EndAt == nil {
		t.Fatalf("%+v", second)
	}
	r.tick(2 * time.Hour)
	r.must(r.s.Expire(ctx))
	r.must(r.s.Expire(ctx))
	if len(r.ended) != 2 || r.ended[1].EndReason != runreport.EndTime {
		t.Fatal(r.ended)
	}
	if got := r.report(first.ID); *got.Viewers != 2 {
		t.Fatal("an old run keeps its numbers", got)
	}
	if _, err := r.s.SetLimits(ctx, "lock:1", runreport.Limits{MaxMembers: -1}); !errors.Is(err, pgstore.ErrInvalid) {
		t.Fatal(err)
	}
	later := r.now.Add(time.Hour)
	_, err = r.s.Restart(ctx, "lock:1")
	r.must(err)
	_, err = r.s.SetLimits(ctx, "lock:1", runreport.Limits{StartAt: &later})
	r.must(err)
	waiting, err := r.s.Waiting(ctx)
	r.must(err)
	if !waiting["lock:1"] {
		t.Fatal("not waiting")
	}
}

func TestAnOutageFreezesTheNumbersUntilTheRecheckIsDone(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	r := open(t, db, "inst_A")
	run := r.start("lock:1")
	for u := int64(1); u <= 3; u++ {
		r.join("lock:1", u)
	}
	for u := int64(4); u <= 5; u++ {
		r.must(r.s.View(ctx, "lock:1", u, true, r.tick(time.Second)))
	}
	r.tick(time.Hour)
	r.must(r.s.Alive(ctx, "lock:1"))
	good := r.now
	r.tick(time.Hour)
	o, opened, err := r.s.Lose(ctx, "lock:1", time.Time{}, 0) // found by a sweep
	r.must(err)
	if !opened || !o.ValidUntil.Equal(good) {
		t.Fatal("valid until the last good check", opened, o.ValidUntil, good)
	}
	if _, again, _ := r.s.Lose(ctx, "lock:1", r.now, 42); again {
		t.Fatal("one notice per outage")
	}
	r.must(r.s.Leave(ctx, "lock:1", 1, false, r.tick(time.Minute)))
	r.must(r.s.Join(ctx, "lock:1", 4, runreport.SourceCheck, r.now))
	got := r.report(run.ID)
	if got.Outage == nil || *got.Joined != 3 || *got.StillIn != 3 {
		t.Fatal("nothing is recorded during an outage", got.Outage, *got.Joined, *got.StillIn)
	}
	r.tick(24 * time.Hour)
	stays, _, err := r.s.Stays(ctx, run.ID, runreport.VisibleFrom(nil), 1, 10, 0)
	r.must(err)
	if *stays[0].Seconds > 3*3600 {
		t.Fatal("the outage counts in no duration", *stays[0].Seconds)
	}
	r.must(r.s.Return(ctx, "lock:1"))
	// 1 left during the outage, 4 joined during it, 5 did not
	inside := map[int64]bool{2: true, 3: true, 4: true}
	asked := 0
	busy := true
	check := func(_ context.Context, _ string, u int64) (bool, bool) {
		if busy && asked == 2 {
			return false, false // Telegram says slow down
		}
		asked++
		return inside[u], true
	}
	r.must(r.s.Recheck(ctx, check, 100))
	got = r.report(run.ID)
	if got.Outage == nil || got.Outage.Done != 2 || got.Outage.Total != 5 {
		t.Fatalf("progress is kept: %+v", got.Outage)
	}
	// removed again in the middle: a new notice, the same valid_until
	o, opened, err = r.s.Lose(ctx, "lock:1", r.tick(time.Second), 42)
	r.must(err)
	if !opened || !o.ValidUntil.Equal(good) {
		t.Fatal(opened, o.ValidUntil)
	}
	r.must(r.s.Return(ctx, "lock:1"))
	busy = false
	restarted := open(t, db, "inst_A") // the process starts again
	restarted.now = r.now
	restarted.must(restarted.s.Recheck(ctx, check, 100))
	got = r.report(run.ID)
	if got.Outage != nil || *got.Joined != 4 || *got.StillIn != 3 || *got.Left != 1 {
		t.Fatal(got.Outage, *got.Joined, *got.StillIn, *got.Left)
	}
	stays, _, err = r.s.Stays(ctx, run.ID, runreport.VisibleFrom(nil), 1, 10, 0)
	r.must(err)
	if !stays[0].LeftInGap || !stays[0].LeftApprox {
		t.Fatalf("%+v", stays[0])
	}
}

func TestACapReachedByTheRecheckEndsOnce(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	r.start("lock:1")
	_, err := r.s.SetLimits(ctx, "lock:1", runreport.Limits{MaxMembers: 1})
	r.must(err)
	for u := int64(1); u <= 3; u++ {
		r.must(r.s.View(ctx, "lock:1", u, true, r.tick(time.Second)))
	}
	_, _, err = r.s.Lose(ctx, "lock:1", r.tick(time.Second), 1)
	r.must(err)
	r.must(r.s.Return(ctx, "lock:1"))
	r.must(r.s.Recheck(ctx, func(context.Context, string, int64) (bool, bool) { return true, true }, 100))
	if len(r.ended) != 1 {
		t.Fatal(r.ended)
	}
}

func TestTenantsAndRightsHold(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	a, b := open(t, db, "inst_A"), open(t, db, "inst_B")
	run := a.start("lock:1")
	if _, err := b.s.Run(ctx, run.ID); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("another tenant's id opens", err)
	}
	b.must(b.s.End(ctx, "lock:1", runreport.EndRemoved))
	if _, err := a.s.Live(ctx, "lock:1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"report_runs", "report_viewers", "report_members", "report_gaps"} {
		if _, err := a.pool.Exec(ctx, "delete from "+table); err == nil {
			t.Fatal("the app may delete from", table)
		}
	}
}

func TestRecorderKeepsOrderAndSwitch(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	rec := runreport.NewRecorder(r.s, nil)
	on := true
	rec.On = func(context.Context) bool { return on }
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { rec.Run(runCtx); close(done) }()
	rec.View("lock:1", 7, true)
	rec.Join("lock:1", 7, runreport.SourceCheck)
	rec.Flush(ctx)
	if got := r.report(run.ID); *got.Joined != 1 {
		t.Fatal(*got.Joined)
	}
	on = false
	rec.Leave("lock:1", 7, false)
	rec.Flush(ctx)
	cancel()
	<-done
	if got := r.report(run.ID); *got.Left != 0 {
		t.Fatal("recorded while switched off")
	}
}

type settings map[string]string

func (s settings) Settings(context.Context) (map[string]string, error) { return s, nil }
func (s settings) SetSetting(_ context.Context, k, v string) error     { s[k] = v; return nil }

func TestRoutesHideWhatIsSwitchedOff(t *testing.T) {
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	r.join("lock:1", 7)
	mux := http.NewServeMux()
	runreport.Routes(mux, runreport.HTTP{Store: r.s, Settings: settings{}, Allow: func(q *http.Request) bool { return q.Header.Get("X-Admin") != "" }})
	do := func(method, path, body string) (int, string) {
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		q.Header.Set("X-Admin", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, q)
		return w.Code, w.Body.String()
	}
	anon := httptest.NewRecorder()
	mux.ServeHTTP(anon, httptest.NewRequest("GET", "/api/runs/"+run.ID, nil))
	if anon.Code != 403 {
		t.Fatal(anon.Code)
	}
	code, body := do("GET", "/api/runs/"+run.ID+"/users", "")
	if code != 200 || !strings.Contains(body, `"joined_at"`) {
		t.Fatal(code, body)
	}
	if code, body := do("GET", "/api/runs/"+run.ID+"/users.csv", ""); code != 200 || !strings.HasPrefix(body, "user_id,") {
		t.Fatal(code, body)
	}
	for _, key := range []string{"times", "viewers", "usertimes", "chart", "left"} {
		if code, body := do("PUT", "/api/report-settings/"+key, `{"value":"0"}`); code != 200 {
			t.Fatal(code, body)
		}
	}
	code, body = do("GET", "/api/runs/"+run.ID, "")
	var got map[string]any
	_ = json.Unmarshal([]byte(body), &got)
	for _, key := range []string{"times", "viewers", "shows", "chart", "left"} {
		if _, there := got[key]; there {
			t.Error("a hidden part was sent:", key)
		}
	}
	if code != 200 || got["joined"] != 1.0 {
		t.Fatal(code, body)
	}
	if _, body := do("GET", "/api/runs/"+run.ID+"/users", ""); strings.Contains(body, "joined_at") {
		t.Fatal(body)
	}
	if code, _ := do("PUT", "/api/report-settings/users", `{"value":"0"}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := do("GET", "/api/runs/"+run.ID+"/users.csv", ""); code != 404 {
		t.Fatal(code)
	}
	if code, _ := do("GET", "/api/runs/ZZZZZZ", ""); code != 404 {
		t.Fatal(code)
	}
	for range 70 {
		code, _ = do("GET", "/api/runs/"+run.ID, "")
	}
	if code != 429 {
		t.Fatal("no lookup limit", code)
	}
}

func TestCSVCellsAreNotFormulas(t *testing.T) {
	var b bytes.Buffer
	if err := runreport.WriteCSV(&b, []runreport.Stay{{UserID: 1, Source: "=cmd()"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "'=cmd()") {
		t.Fatal(b.String())
	}
}

func TestCodes(t *testing.T) {
	if got, ok := runreport.ParseCode(" j7k2qx "); !ok || got != "J7K2QX" {
		t.Fatal(got, ok)
	}
	for _, bad := range []string{"", "J7K2Q", "J7K2QXX", "J7K2Q0", "J7K2QI"} {
		if _, ok := runreport.ParseCode(bad); ok {
			t.Error(bad)
		}
	}
}

func TestLostEventsAreShownAndRepairedByARecheck(t *testing.T) {
	ctx := context.Background()
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	r.join("lock:1", 1)
	r.must(r.s.View(ctx, "lock:1", 2, true, r.tick(time.Second))) // their join is lost
	r.must(r.s.Lost(ctx, "lock:1", 2))
	got := r.report(run.ID)
	if got.Lost == nil || got.Lost.Events != 2 || !got.Lost.Checking || got.Outage != nil || len(got.Gaps) != 0 {
		t.Fatal(got.Lost, got.Outage, got.Gaps)
	}
	// 1 left unseen, 2 is inside
	check := func(_ context.Context, _ string, user int64) (bool, bool) { return user == 2, true }
	r.must(r.s.Recheck(ctx, check, 10))
	got = r.report(run.ID)
	if *got.Joined != 2 || *got.StillIn != 1 || *got.Left != 1 || got.Lost.Checking || got.Lost.Events != 2 {
		t.Fatal(*got.Joined, *got.StillIn, *got.Left, got.Lost)
	}
	stays, _, err := r.s.Stays(ctx, run.ID, runreport.VisibleFrom(nil), 0, 10, 0)
	r.must(err)
	for _, s := range stays {
		if !s.Approx {
			t.Fatal("a time nobody saw is approximate", s)
		}
	}
}

func TestAFullQueueMarksTheRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r := open(t, newDB(t), "inst_A")
	run := r.start("lock:1")
	rec := runreport.NewRecorder(r.s, slog.New(slog.DiscardHandler))
	for i := range 8195 {
		rec.View("lock:1", int64(i%3+1), true)
	}
	go rec.Run(ctx)
	rec.Flush(ctx)
	rec.Flush(ctx)
	if got := r.report(run.ID); got.Lost == nil || got.Lost.Events != 3 {
		t.Fatal(got.Lost)
	}
}
