package store_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// reportsDB opens CREATOR_TEST_DSN and refuses to skip silently when
// CREATOR_REQUIRE_DB=1 (set it in CI so a missing database fails the build).
func reportsDB(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	if os.Getenv("CREATOR_TEST_DSN") == "" && os.Getenv("CREATOR_REQUIRE_DB") != "" {
		t.Fatal("CREATOR_REQUIRE_DB is set but CREATOR_TEST_DSN is not")
	}
	s := open(t) // skips (loudly, with a reason) without the DSN; takes the suite-wide lock
	pool := rawPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `truncate traffic_reports, traffic_usage, traffic_ledger, traffic_accounts, instances, subscriptions, purchases, plans, product_versions, products, servers, topups,
		package_orders, packages, package_plans, creatorbot_users cascade`); err != nil {
		t.Fatal(err)
	}
	return s, pool
}

func ts(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

type rp struct { // a purchase fixture
	id, user, plan, kind, state, asset string
	price                              int64
	created                            string
	desired, observed                  string // of its instance ("" = no instance)
	pkg                                string
}

// The scenario is built so every rule in Reports has a row that must be
// counted and a row that must not. "Now" is 2026-12-10 12:00Z = 15:30 in
// Tehran (UTC+3:30, no DST): Tehran midnight is 20:30Z the evening before.
func seedReports(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()
	ex := func(q string, a ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	ex(`insert into servers (id, capacity) values ('s1', 100)`)
	ex(`insert into products (id, slug, title) values ('up', 'up', 'Uploader'), ('vpn', 'vpn', 'VPN')`)
	ex(`insert into product_versions (id, product_id, version, artifact_ref, released) values ('v_up','up','1','a',true), ('v_vpn','vpn','1','a',true)`)
	plan := func(id, product, title string, price int64, asset string, free, archived bool) {
		v := "v_" + product
		ex(`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, free, archived)
		    values ($1,$2,$3,$4,$5,$6,30,$7,$8)`, id, product, v, title, price, asset, free, archived)
	}
	plan("plan_up", "up", "Monthly", 1_000_000_000, "TON", false, false)
	plan("plan_up_free", "up", "Free", 0, "-", true, false)
	plan("plan_up_usdt", "up", "Dollars", 5, "USDT", false, false)
	plan("plan_vpn", "vpn", "VPN month", 1_000_000_000, "TON", false, false)
	plan("pkgbot:up", "up", "package bot", 0, "-", true, true)

	pplan := func(id string, price int64, free bool) {
		asset := "TON"
		if free {
			asset = "-"
		}
		ex(`insert into package_plans (id, title, free, price_minor, price_asset, term_days, max_bots, ram_mb, cpu_millis)
		    values ($1,$1,$2,$3,$4,30,5,1000,1000)`, id, free, price, asset)
	}
	pplan("pk_paid", 3_000_000_000, false)
	pplan("pkf", 0, true)
	pkg := func(id, user, plan, started, expires string) {
		ex(`insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until) values ($1,$2,$3,$4,$5,$5)`,
			id, user, plan, ts(started), ts(expires))
	}
	pkg("pk1", "user:20", "pk_paid", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z") // live, paid
	pkg("pk2", "user:21", "pkf", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z")     // live, free
	pkg("pk3", "user:22", "pk_paid", "2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z") // expired
	pkg("pk4", "user:30", "pk_paid", "2026-11-01T00:00:00Z", "2027-01-01T00:00:00Z") // live, paid
	order := func(id, user, plan, kind, state string, price int64, free bool, pk, created string) {
		failure := (*string)(nil)
		if state == "refused" || state == "failed" {
			f := "x"
			failure = &f
		}
		var pkp *string
		if pk != "" {
			pkp = &pk
		}
		asset := "TON"
		if free {
			asset = "-"
		}
		ex(`insert into package_orders (id, user_id, plan_id, kind, free, price_minor, price_asset, state, package_id, failure, created_at)
		    values ($1,$2,$3,$4,$5,$6,$7,$8::package_order_state,$9,$10,$11)`,
			id, user, plan, kind, free, price, asset, state, pkp, failure, ts(created))
	}
	order("o1", "user:20", "pk_paid", "new", "completed", 3_000_000_000, false, "pk1", "2026-12-09T10:00:00Z")
	order("o2", "user:20", "pk_paid", "renewal", "completed", 3_000_000_000, false, "pk1", "2026-12-05T10:00:00Z")
	order("o3", "user:20", "pk_paid", "new", "refused", 3_000_000_000, false, "", "2026-12-06T10:00:00Z")
	order("o4", "user:20", "pk_paid", "new", "failed", 3_000_000_000, false, "", "2026-12-06T11:00:00Z")
	order("o5", "user:21", "pkf", "new", "completed", 0, true, "pk2", "2026-12-08T10:00:00Z")
	order("o6", "user:22", "pk_paid", "new", "completed", 3_000_000_000, false, "pk3", "2026-11-30T10:00:00Z") // previous window

	// A renewed bot's long-lived subscription.
	ex(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until, renewals)
	    values ('s_u12','user:12','plan_up','v_up',$1,$2,$2,1)`, ts("2026-12-01T09:00:00Z"), ts("2027-01-01T00:00:00Z"))

	buys := []rp{
		{id: "p1", user: "user:11", plan: "plan_up", kind: "new", state: "completed", asset: "TON", price: 1_000_000_000, created: "2026-12-09T20:31:00Z", desired: "running", observed: "running"}, // Tehran 12-10
		{id: "p2", user: "user:12", plan: "plan_up", kind: "renewal", state: "completed", asset: "TON", price: 1_000_000_000, created: "2026-12-08T09:00:00Z"},
		{id: "p3", user: "user:13", plan: "plan_up", kind: "new", state: "completed", asset: "TON", price: 1_000_000_000, created: "2026-12-09T20:29:00Z", desired: "running", observed: "running"}, // Tehran 12-09 23:59
		{id: "p4", user: "user:14", plan: "plan_up", kind: "new", state: "held", asset: "TON", price: 1_000_000_000, created: "2026-12-06T09:00:00Z"},
		{id: "p5", user: "user:15", plan: "plan_up", kind: "new", state: "failed", asset: "TON", price: 1_000_000_000, created: "2026-12-06T09:00:00Z"},
		{id: "p6", user: "user:16", plan: "plan_up", kind: "new", state: "refused", asset: "TON", price: 1_000_000_000, created: "2026-12-06T09:00:00Z"},
		{id: "p7", user: "user:17", plan: "plan_up_free", kind: "new", state: "completed", asset: "-", price: 0, created: "2026-12-10T08:00:00Z", desired: "running", observed: "failed"},
		{id: "p8", user: "user:18", plan: "plan_up", kind: "new", state: "completed", asset: "TON", price: 2_000_000_000, created: "2026-12-01T09:00:00Z", desired: "running", observed: "running"}, // previous window
		{id: "p9", user: "user:19", plan: "plan_up_usdt", kind: "new", state: "completed", asset: "USDT", price: 5, created: "2026-12-07T09:00:00Z", desired: "removed", observed: "gone"},
		{id: "p10", user: "user:23", plan: "plan_vpn", kind: "new", state: "completed", asset: "TON", price: 1_000_000_000, created: "2026-12-06T08:00:00Z", desired: "running", observed: "running"},
		// A bot made inside a package: a free hidden purchase, never counted.
		{id: "c1", user: "user:20", plan: "pkgbot:up", kind: "new", state: "completed", asset: "-", price: 0, created: "2026-12-09T11:00:00Z", desired: "running", observed: "running", pkg: "pk1"},
	}
	for _, b := range buys {
		created := ts(b.created)
		free := b.price == 0
		var sub, inst, server *string
		if b.state == "completed" {
			s := "s_" + b.id
			if b.id == "p2" {
				s = "s_u12"
			} else {
				pk := (*string)(nil)
				if b.pkg != "" {
					pk = &b.pkg
				}
				ex(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until, package_id)
				    values ($1,$2,$3,$4,$5,$6,$6,$7)`, s, b.user, b.plan, "v_"+productOf(b.plan), created, created.AddDate(0, 0, 30), pk)
			}
			sub = &s
			if b.kind == "new" {
				i, sv := "i_"+b.id, "s1"
				inst, server = &i, &sv
				ex(`insert into instances (id, subscription_id, product_id, version_id, server_id, desired, observed, observed_at, created_at)
				    values ($1,$2,$3,$4,'s1',$5::instance_desired,$6::instance_observed,$7,$8)`,
					i, s, productOf(b.plan), "v_"+productOf(b.plan), b.desired, b.observed, created, created)
			}
		}
		var failure, renews, pk *string
		if b.state == "failed" || b.state == "refused" {
			f := "x"
			failure = &f
		}
		if b.kind == "renewal" {
			r := "s_u12"
			renews = &r
		}
		if b.pkg != "" {
			pk = &b.pkg
		}
		quota := 0
		if b.pkg != "" {
			quota = 60
		}
		ex(`insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, state, subscription_id, instance_id, failure,
		        server_id, kind, free, renews_subscription_id, package_id, quota_mb, quota_cpu_millis, created_at)
		    values ($1,$2,$3,$4,$5,$6,$7::purchase_state,$8,$9,$10,$11,$12::purchase_kind,$13,$14,$15,$16,$16,$17)`,
			b.id, b.user, b.plan, "v_"+productOf(b.plan), b.price, b.asset, b.state, sub, inst, failure, server, b.kind, free, renews, pk, quota, created)
	}

	// Subscriptions with a bot and no purchase, to exercise "ended" and "paying".
	sub := func(id, user, plan, started, expires, grace string, bot bool) {
		ex(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
		    values ($1,$2,$3,'v_up',$4,$5,$6)`, id, user, plan, ts(started), ts(expires), ts(grace))
		if bot {
			ex(`insert into instances (id, subscription_id, product_id, version_id, server_id, desired, created_at)
			    values ($1,$2,'up','v_up','s1','removed',$3)`, "i_"+id, id, ts("2026-11-01T00:00:00Z"))
		}
	}
	sub("e1", "user:41", "plan_up", "2026-11-01T00:00:00Z", "2026-12-08T00:00:00Z", "2026-12-08T10:00:00Z", true)       // ended in this window
	sub("e_prev", "user:42", "plan_up", "2026-11-01T00:00:00Z", "2026-11-29T00:00:00Z", "2026-11-29T10:00:00Z", true)   // ended in the previous one
	sub("e_future", "user:43", "plan_up", "2026-11-01T00:00:00Z", "2026-12-10T10:00:00Z", "2026-12-10T18:00:00Z", true) // ends later today: not yet
	sub("e_renewed", "user:40", "plan_up", "2026-11-01T00:00:00Z", "2027-01-01T00:00:00Z", "2027-01-01T00:00:00Z", true)
	sub("x_expired", "user:31", "plan_up", "2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z", "2026-02-01T00:00:00Z", false)
	sub("x_free", "user:32", "plan_up_free", "2026-11-01T00:00:00Z", "2027-01-01T00:00:00Z", "2027-01-01T00:00:00Z", false)
	sub("x_svc", "svc:probe", "plan_up", "2026-11-01T00:00:00Z", "2027-01-01T00:00:00Z", "2027-01-01T00:00:00Z", false) // not a Telegram user
}

func productOf(plan string) string {
	switch plan {
	case "plan_vpn":
		return "vpn"
	}
	return "up"
}

func TestReportsCountsOnlyWhatWasReallyCaptured(t *testing.T) {
	s, pool := reportsDB(t)
	seedReports(t, pool)
	now := ts("2026-12-10T12:00:00Z")

	r, err := s.Reports(context.Background(), now, 7)
	if err != nil {
		t.Fatal(err)
	}
	if r.Days != 7 || r.From != "2026-12-04" || r.To != "2026-12-10" || r.PreviousFrom != "2026-11-27" || r.PreviousTo != "2026-12-03" ||
		r.RevenueAsset != "TON" {
		t.Fatalf("window: %+v", r)
	}
	if len(r.Daily) != 7 || r.Daily[0].Day != "2026-12-04" || r.Daily[6].Day != "2026-12-10" {
		t.Fatalf("daily is not 7 oldest-first days: %+v", r.Daily)
	}
	want := creatorv1.ReportCounts{
		// new: p1 p3 p7 p9 p10 + packages o1 o5; renewals: p2 + o2. Held, failed,
		// refused purchases and package orders and the package bot c1 are absent.
		Purchases: 7, Renewals: 2, PaidPurchases: 7,
		// p1 p2 p3 p10 = 4 TON, o1 o2 = 6 TON. The USDT and the free ones add nothing.
		RevenueMinor: 10_000_000_000, OtherAssetPurchases: 1,
		NewUsers: 9, NewBots: 6, Ended: 1,
	}
	if r.Totals != want {
		t.Errorf("totals\n got %+v\nwant %+v", r.Totals, want)
	}
	prev := creatorv1.ReportCounts{Purchases: 2, PaidPurchases: 2, RevenueMinor: 5_000_000_000, NewUsers: 2, NewBots: 1, Ended: 1}
	if r.Previous != prev {
		t.Errorf("previous\n got %+v\nwant %+v", r.Previous, prev)
	}

	// The Tehran day boundary: 20:29Z is still the 9th, 20:31Z is the 10th.
	day := map[string]creatorv1.ReportCounts{}
	var sum creatorv1.ReportCounts
	for _, d := range r.Daily {
		day[d.Day] = d.ReportCounts
		sum.Purchases += d.Purchases
		sum.RevenueMinor += d.RevenueMinor
	}
	if sum.Purchases != want.Purchases || sum.RevenueMinor != want.RevenueMinor {
		t.Errorf("days do not add up to the totals: %+v", sum)
	}
	if d := day["2026-12-10"]; d.Purchases != 2 || d.PaidPurchases != 1 || d.RevenueMinor != 1_000_000_000 || d.NewBots != 2 {
		t.Errorf("12-10: %+v", d)
	}
	if d := day["2026-12-09"]; d.Purchases != 2 || d.RevenueMinor != 4_000_000_000 {
		t.Errorf("12-09: %+v", d)
	}
	if d := day["2026-12-08"]; d.Renewals != 1 || d.Purchases != 1 || d.Ended != 1 {
		t.Errorf("12-08: %+v", d)
	}
	if d := day["2026-12-03"]; d.Purchases != 0 {
		t.Errorf("a day outside the window: %+v", d)
	}
	if d := day["2026-12-04"]; d != (creatorv1.ReportCounts{}) {
		t.Errorf("an empty day must be all zeros: %+v", d)
	}

	if r.ActiveBotsNow != 5 || r.PayingCustomers != 9 {
		t.Errorf("active %d (want 5), paying %d (want 9)", r.ActiveBotsNow, r.PayingCustomers)
	}
	if len(r.ByProduct) != 2 || r.ByProduct[0] != (creatorv1.ReportProduct{Product: "up", Title: "Uploader", Purchases: 5, RevenueMinor: 3_000_000_000, Running: 4}) ||
		r.ByProduct[1] != (creatorv1.ReportProduct{Product: "vpn", Title: "VPN", Purchases: 1, RevenueMinor: 1_000_000_000, Running: 1}) {
		t.Errorf("by product: %+v", r.ByProduct)
	}
	wantPlans := []creatorv1.ReportPlan{
		{Kind: "package", Plan: "pk_paid", Title: "pk_paid", Purchases: 2, RevenueMinor: 6_000_000_000},
		{Kind: "plan", Plan: "plan_up", Title: "Monthly", Product: "up", Purchases: 3, RevenueMinor: 3_000_000_000},
		{Kind: "plan", Plan: "plan_vpn", Title: "VPN month", Product: "vpn", Purchases: 1, RevenueMinor: 1_000_000_000},
		{Kind: "package", Plan: "pkf", Title: "pkf", Purchases: 1},
		{Kind: "plan", Plan: "plan_up_free", Title: "Free", Product: "up", Purchases: 1},
		{Kind: "plan", Plan: "plan_up_usdt", Title: "Dollars", Product: "up", Purchases: 1},
	}
	if len(r.ByPlan) != len(wantPlans) {
		t.Fatalf("by plan: %+v", r.ByPlan)
	}
	for i := range wantPlans {
		if r.ByPlan[i] != wantPlans[i] {
			t.Errorf("by plan[%d]\n got %+v\nwant %+v", i, r.ByPlan[i], wantPlans[i])
		}
	}
}

func TestReportsWindowsAndEmptyDatabase(t *testing.T) {
	s, pool := reportsDB(t)
	now := ts("2026-12-10T12:00:00Z")
	for _, days := range []int{7, 30, 90} {
		r, err := s.Reports(context.Background(), now, days)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Daily) != days || r.Daily[days-1].Day != "2026-12-10" {
			t.Fatalf("%d days: %d rows, last %q", days, len(r.Daily), r.Daily[len(r.Daily)-1].Day)
		}
		if r.ByProduct == nil || r.ByPlan == nil {
			t.Error("lists must be [] not null")
		}
		if r.Totals != (creatorv1.ReportCounts{}) || r.PayingCustomers != 0 || r.ActiveBotsNow != 0 {
			t.Errorf("empty database reports %+v", r)
		}
	}
	// The same instant is a different Tehran day: 21:00Z is already tomorrow there.
	r, err := s.Reports(context.Background(), ts("2026-12-10T21:00:00Z"), 7)
	if err != nil || r.To != "2026-12-11" {
		t.Fatalf("21:00Z is 00:30 on the 11th in Tehran: %v %q", err, r.To)
	}
	if _, err := s.Reports(context.Background(), now, 0); err == nil {
		t.Error("days 0 accepted")
	}

	seedReports(t, pool)
	// A 30-day window sees the previous-window rows as ordinary days.
	r30, err := s.Reports(context.Background(), now, 30)
	if err != nil {
		t.Fatal(err)
	}
	if r30.Totals.Purchases != 9 || r30.Totals.RevenueMinor != 15_000_000_000 {
		t.Errorf("30 days: %+v", r30.Totals)
	}
}
