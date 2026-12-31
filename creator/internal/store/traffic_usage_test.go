package store_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Usage recording against a real Postgres (LAW-TRAFFIC-01). This is the
// test that was missing: the first shipped insert targeted
// on conflict (report_id) while the key is composite, so every report
// failed with 42P10 and no usage was ever recorded — and the two pure
// unit tests could not see it.

func seedTraffic(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	s := open(t)
	pool := rawPool(t)
	ctx := context.Background()
	ex := func(q string, a ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	ex(`insert into products (id, slug, title) values ('prod_t', 'traffic-bot', 'Traffic Bot')`)
	ex(`insert into product_versions (id, product_id, version, artifact_ref, released)
	    values ('ver_t', 'prod_t', '1.0.0', 'registry/traffic@sha256:aaa', true)`)
	ex(`insert into plans (id, product_id, version_id, title, price_minor, price_asset,
	        term_days, renewable, grace_period_days, traffic_bytes)
	    values ('plan_t', 'prod_t', 'ver_t', 'Monthly', 1000000000, 'TON', 30, true, 3, 1000)`)
	for _, sub := range []struct{ id, user, inst string }{
		{"sub_1", "user:1", "inst_1"},
		{"sub_2", "user:1", "inst_2"},
		{"sub_3", "user:2", "inst_3"},
	} {
		ex(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
		    values ($1, $2, 'plan_t', 'ver_t', now(), now() + interval '30 days', now() + interval '33 days')`,
			sub.id, sub.user)
		ex(`insert into instances (id, subscription_id, product_id, version_id)
		    values ($1, $2, 'prod_t', 'ver_t')`, sub.inst, sub.id)
	}
	return s, pool
}

func report(id, inst, source, service string, down, up int64) creatorv1.TrafficReport {
	return creatorv1.TrafficReport{ReportID: id, Instance: inst, Source: source,
		Service: service, DownloadBytes: down, UploadBytes: up, OccurredAt: time.Now()}
}

// trafficInvariant proves the account, the ledger, the reports and the
// per-bot breakdown all tell the same story for one customer.
func trafficInvariant(t *testing.T, pool *pgxpool.Pool, user string) {
	t.Helper()
	ctx := context.Background()
	var granted, used, ledgerGranted, ledgerUsed, reportBytes, botBytes int64
	var alert bool
	err := pool.QueryRow(ctx, `
		select a.granted_bytes, a.used_bytes, a.alert_open,
		  coalesce((select sum(granted_delta) from traffic_ledger l where l.user_id = a.user_id), 0),
		  coalesce((select sum(used_delta) from traffic_ledger l where l.user_id = a.user_id), 0),
		  coalesce((select sum(download_bytes + upload_bytes) from traffic_reports r where r.user_id = a.user_id), 0),
		  coalesce((select sum(used_bytes) from traffic_usage u where u.user_id = a.user_id), 0)
		from traffic_accounts a where a.user_id = $1`, user).
		Scan(&granted, &used, &alert, &ledgerGranted, &ledgerUsed, &reportBytes, &botBytes)
	if err != nil {
		t.Fatalf("invariant read %s: %v", user, err)
	}
	if granted != ledgerGranted || used != ledgerUsed || used != reportBytes || used != botBytes {
		t.Fatalf("invariant %s: granted %d/%d used %d ledger %d reports %d bots %d",
			user, granted, ledgerGranted, used, ledgerUsed, reportBytes, botBytes)
	}
	if alert != (used > granted) {
		t.Fatalf("invariant %s: alert_open %v but used %d granted %d", user, alert, used, granted)
	}
}

func grant(t *testing.T, s *store.Store, user string, bytes int64) {
	t.Helper()
	if _, err := s.EditTraffic(context.Background(), creatorv1.AdminTrafficEdit{
		User: user, Key: "grant-" + user, GrantedBytes: bytes,
		Actor: "test", Reason: "seed"}); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficUsageRecordsAndDeductsOnce(t *testing.T) {
	s, pool := seedTraffic(t)
	ctx := context.Background()
	grant(t, s, "user:1", 1000)

	st, crossed, err := s.RecordTrafficUsage(ctx, report("r1", "inst_1", "bot", "", 300, 100))
	if err != nil {
		t.Fatalf("first report: %v", err)
	}
	if crossed || st.UsedBytes != 400 || st.RemainingBytes != 600 || st.Open {
		t.Fatalf("after first report: %+v crossed %v", st, crossed)
	}
	if len(st.Bots) != 1 || st.Bots[0].Instance != "inst_1" ||
		st.Bots[0].DownloadBytes != 300 || st.Bots[0].UploadBytes != 100 {
		t.Fatalf("per-bot breakdown: %+v", st.Bots)
	}

	// Redelivery of the same report deducts nothing twice.
	st, crossed, err = s.RecordTrafficUsage(ctx, report("r1", "inst_1", "bot", "", 300, 100))
	if err != nil || crossed || st.UsedBytes != 400 {
		t.Fatalf("redelivery: %+v crossed %v err %v", st, crossed, err)
	}
	// The same id with different bytes is not a redelivery.
	if _, _, err := s.RecordTrafficUsage(ctx, report("r1", "inst_1", "bot", "", 301, 100)); err == nil {
		t.Fatal("redelivery with different bytes was accepted")
	}
	// The same report id on another bot of the same account is its own
	// report, deducted from the same account balance.
	st, _, err = s.RecordTrafficUsage(ctx, report("r1", "inst_2", "bot", "", 50, 0))
	if err != nil || st.UsedBytes != 450 || len(st.Bots) != 2 {
		t.Fatalf("second bot: %+v err %v", st, err)
	}
	// baseprog reports its own download/upload for the same instance
	// under its own id scope; its redelivery also deducts once.
	st, _, err = s.RecordTrafficUsage(ctx, report("r1", "inst_1", "baseprog", "music", 200, 50))
	if err != nil || st.UsedBytes != 700 {
		t.Fatalf("baseprog report: %+v err %v", st, err)
	}
	st, _, err = s.RecordTrafficUsage(ctx, report("r1", "inst_1", "baseprog", "music", 200, 50))
	if err != nil || st.UsedBytes != 700 {
		t.Fatalf("baseprog redelivery: %+v err %v", st, err)
	}
	trafficInvariant(t, pool, "user:1")
}

func TestTrafficCrossingOpensPurchaseExactlyOnce(t *testing.T) {
	s, pool := seedTraffic(t)
	ctx := context.Background()
	grant(t, s, "user:1", 1000)

	st, crossed, err := s.RecordTrafficUsage(ctx, report("a", "inst_1", "bot", "", 1000, 0))
	if err != nil || crossed || st.Open || st.RemainingBytes != 0 {
		t.Fatalf("exactly at balance must stay closed: %+v crossed %v err %v", st, crossed, err)
	}
	st, crossed, err = s.RecordTrafficUsage(ctx, report("b", "inst_2", "bot", "", 1, 0))
	if err != nil || !crossed || !st.Open || st.OverBytes != 1 {
		t.Fatalf("crossing report: %+v crossed %v err %v", st, crossed, err)
	}
	_, crossed, err = s.RecordTrafficUsage(ctx, report("c", "inst_1", "bot", "", 10, 0))
	if err != nil || crossed {
		t.Fatalf("already over must not cross again: crossed %v err %v", crossed, err)
	}
	trafficInvariant(t, pool, "user:1")
}

func TestTrafficUsageConcurrentReportsDeductOnce(t *testing.T) {
	s, pool := seedTraffic(t)
	ctx := context.Background()
	grant(t, s, "user:1", 1000)

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = s.RecordTrafficUsage(ctx, report("same", "inst_1", "bot", "", 100, 0))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	st, err := s.TrafficStatus(ctx, "user:1")
	if err != nil || st.UsedBytes != 100 {
		t.Fatalf("same report %d times deducted %+v err %v", n, st, err)
	}

	// Distinct reports from two bots of one account race over the limit:
	// every byte lands once and exactly one report is the crossing.
	crossed := make([]bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			inst := "inst_1"
			if i%2 == 1 {
				inst = "inst_2"
			}
			_, crossed[i], errs[i] = s.RecordTrafficUsage(ctx,
				report(fmt.Sprintf("d%d", i), inst, "bot", "", 100, 0))
		}(i)
	}
	wg.Wait()
	crossings := 0
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("distinct goroutine %d: %v", i, errs[i])
		}
		if crossed[i] {
			crossings++
		}
	}
	st, err = s.TrafficStatus(ctx, "user:1")
	if err != nil || st.UsedBytes != 2100 || !st.Open || crossings != 1 {
		t.Fatalf("concurrent distinct: %+v crossings %d err %v", st, crossings, err)
	}
	trafficInvariant(t, pool, "user:1")
}

func TestTrafficUsageAfterInstanceTransfer(t *testing.T) {
	s, pool := seedTraffic(t)
	ctx := context.Background()
	grant(t, s, "user:1", 1000)
	grant(t, s, "user:2", 1000)
	if _, _, err := s.RecordTrafficUsage(ctx, report("before", "inst_1", "bot", "", 100, 0)); err != nil {
		t.Fatal(err)
	}
	// The instance moves to another customer.
	if _, err := pool.Exec(ctx, `update subscriptions set user_id = 'user:2' where id = 'sub_1'`); err != nil {
		t.Fatal(err)
	}
	st, _, err := s.RecordTrafficUsage(ctx, report("after", "inst_1", "bot", "", 40, 0))
	if err != nil {
		t.Fatal(err)
	}
	if st.User != "user:2" || st.UsedBytes != 40 {
		t.Fatalf("new owner account: %+v", st)
	}
	old, err := s.TrafficStatus(ctx, "user:1")
	if err != nil || old.UsedBytes != 100 || len(old.Bots) != 1 || old.Bots[0].UsedBytes != 100 {
		t.Fatalf("old owner breakdown moved: %+v err %v", old, err)
	}
	trafficInvariant(t, pool, "user:1")
	trafficInvariant(t, pool, "user:2")
}

func TestTrafficUsageRejectsBrokenReports(t *testing.T) {
	s, _ := seedTraffic(t)
	ctx := context.Background()
	grant(t, s, "user:1", 1000)
	for name, r := range map[string]creatorv1.TrafficReport{
		"zero":           report("z", "inst_1", "bot", "", 0, 0),
		"negative":       report("n", "inst_1", "bot", "", -1, 2),
		"oversize":       report("o", "inst_1", "bot", "", store.MaxTrafficReportBytes, 1),
		"unknown bot":    report("u", "inst_nope", "bot", "", 10, 0),
		"baseprog bare":  report("b", "inst_1", "baseprog", "", 10, 0),
		"unknown source": report("s", "inst_1", "other", "", 10, 0),
		"missing id":     report("", "inst_1", "bot", "", 10, 0),
		"missing bot":    report("m", "", "bot", "", 10, 0),
	} {
		if _, _, err := s.RecordTrafficUsage(ctx, r); err == nil {
			t.Fatalf("%s report was accepted", name)
		}
	}
	st, err := s.TrafficStatus(ctx, "user:1")
	if err != nil || st.UsedBytes != 0 {
		t.Fatalf("broken reports deducted: %+v err %v", st, err)
	}
}

func TestTrafficSchemaRefusesOrphansAndBrokenSplits(t *testing.T) {
	_, pool := seedTraffic(t)
	ctx := context.Background()
	for name, q := range map[string]string{
		"usage for a missing instance": `insert into traffic_usage
			(instance_id, user_id, used_bytes, download_bytes, upload_bytes)
			values ('inst_nope', 'user:1', 10, 10, 0)`,
		"report for a missing instance": `insert into traffic_reports
			(report_id, instance_id, user_id, source, download_bytes, upload_bytes, occurred_at)
			values ('x', 'inst_nope', 'user:1', 'bot', 10, 0, now())`,
		"used not download plus upload": `insert into traffic_usage
			(instance_id, user_id, used_bytes, download_bytes, upload_bytes)
			values ('inst_1', 'user:1', 99, 10, 0)`,
		"usage ledger without instance": `insert into traffic_ledger
			(id, user_id, kind, used_delta) values ('bad1', 'user:1', 'usage', 10)`,
		"alert disagreeing with balance": `insert into traffic_accounts
			(user_id, granted_bytes, used_bytes, alert_open)
			values ('user:9', 100, 50, true)`,
	} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Fatalf("schema accepted %s", name)
		}
	}
}
