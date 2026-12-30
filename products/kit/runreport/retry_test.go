package runreport_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/runreport"
)

// failViews makes every write of user's view fail, the first times tries. The
// tries are counted by a sequence, which a rolled back write does not undo.
func failViews(t *testing.T, ownerDSN string, user int64, times int) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	_, err = c.Exec(ctx, fmt.Sprintf(`create sequence fail_%[1]d; grant usage on sequence fail_%[1]d to rrtest_app;
		create function fail_%[1]d() returns trigger language plpgsql as $$ begin
			if new.user_id = %[1]d and nextval('fail_%[1]d') <= %[2]d then raise exception 'injected'; end if;
			return new; end $$;
		create trigger fail_%[1]d before insert on report_viewers for each row execute function fail_%[1]d()`, user, times))
	if err != nil {
		t.Fatal(err)
	}
}

func TestAFailedWriteIsTriedAgainAndCountedLostOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db := newDB(t)
	r := open(t, db, "inst_A")
	run := r.start("lock:1")
	failViews(t, db.OwnerDSN, 1, 2)    // the third try works
	failViews(t, db.OwnerDSN, 2, 1000) // never works
	rec := runreport.NewRecorder(r.s, slog.New(slog.DiscardHandler))
	go rec.Run(ctx)

	rec.View("lock:1", 1, true)
	rec.Flush(ctx)
	rec.Flush(ctx)
	if got := r.report(run.ID); got.Lost != nil || *got.Viewers != 1 {
		t.Fatal("a write that worked on a later try", got.Lost, *got.Viewers)
	}

	rec.View("lock:1", 2, true)
	rec.Flush(ctx)
	rec.Flush(ctx)
	if got := r.report(run.ID); got.Lost == nil || got.Lost.Events != 1 || *got.Viewers != 1 {
		t.Fatal("a write that never worked", got.Lost, *got.Viewers)
	}
}
