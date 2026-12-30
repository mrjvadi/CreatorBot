package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/instance"
)

// buy runs a purchase to completion and returns the instance id.
func (r *rig) buy(t *testing.T, user, plan, key, title, username string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: r.hub, User: user, Plan: plan, Key: key,
		Title: title, Username: username, Settings: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, err := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: user})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range list.Items {
		if i.Title == title {
			return i.ID
		}
	}
	t.Fatalf("no instance titled %q for %s: %+v", title, user, list)
	return ""
}

func (r *rig) cancel(user, inst string) (creatorv1.Instance, error) {
	return r.api.RenewalCancel(context.Background(), creatorv1.RenewalRequest{Caller: r.hub, User: user, Instance: inst})
}
func (r *rig) resume(user, inst string) (creatorv1.Instance, error) {
	return r.api.RenewalResume(context.Background(), creatorv1.RenewalRequest{Caller: r.hub, User: user, Instance: inst})
}

func TestCancelAndResumeAreTheOwnersAndIdempotent(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	id := r.buy(t, "user:7", "plan_pro", "k1", "Shop", "shop_bot")

	if _, err := r.cancel("user:9", id); err == nil {
		t.Fatal("a stranger cancelled someone else's renewal")
	} else if c, _ := code(err); c != api.CodeNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
	if _, err := r.api.RenewalCancel(ctx, creatorv1.RenewalRequest{Caller: r.hub, Instance: id}); err == nil {
		t.Fatal("cancel without a user was accepted")
	}
	if _, err := r.api.RenewalCancel(ctx, creatorv1.RenewalRequest{Caller: creatorv1.Caller{ServiceID: "panel", ServiceKey: "bad"}, User: "user:7", Instance: id}); err == nil {
		t.Fatal("a wrong key cancelled")
	}

	v, err := r.cancel("user:7", id)
	if err != nil || !v.Cancelled || v.Renewable {
		t.Fatalf("cancel: %+v %v", v, err)
	}
	// Cancelling is "do not renew", not "stop now": the bot keeps its term.
	if v.Desired != "running" || v.Health != api.HealthHealthy || !v.ExpiresAt.After(r.now) {
		t.Fatalf("cancel changed more than the renewal: %+v", v)
	}
	again, err := r.cancel("user:7", id)
	if err != nil || !again.Cancelled || again.ExpiresAt != v.ExpiresAt || again.GraceUntil != v.GraceUntil {
		t.Fatalf("second cancel: %+v %v", again, err)
	}
	// The time of the first cancel survives the second.
	o, _ := r.store.Owned(ctx, instance.ID(id))
	first := o.Subscription.CancelledAt
	r.now = r.now.Add(time.Hour)
	_, _ = r.cancel("user:7", id)
	o, _ = r.store.Owned(ctx, instance.ID(id))
	if !o.Subscription.CancelledAt.Equal(first) {
		t.Fatal("a repeated cancel moved cancelled_at")
	}

	if _, err := r.resume("user:9", id); err == nil {
		t.Fatal("a stranger resumed")
	}
	res, err := r.resume("user:7", id)
	if err != nil || res.Cancelled || !res.Renewable {
		t.Fatalf("resume: %+v %v", res, err)
	}
	res2, err := r.resume("user:7", id)
	if err != nil || res2.Cancelled {
		t.Fatalf("second resume: %+v %v", res2, err)
	}
}

func TestResumeAfterTheTermIsRefusedAndCancelAfterGraceToo(t *testing.T) {
	r := setup(t)
	id := r.buy(t, "user:7", "plan_pro", "k1", "Shop", "shop_bot")
	if _, err := r.cancel("user:7", id); err != nil {
		t.Fatal(err)
	}
	id2 := r.buy(t, "user:8", "plan_pro", "k2", "Other", "other_bot")
	o, _ := r.store.Owned(context.Background(), instance.ID(id))

	// In grace the term is over: resume is refused, the bot still runs.
	r.now = o.Subscription.ExpiresAt.Add(time.Hour)
	if _, err := r.resume("user:7", id); err == nil {
		t.Fatal("resumed after expiry")
	} else if c, reason := code(err); c != api.CodeFailedPrecondition || reason != api.ReasonTermOver {
		t.Fatalf("want failed_precondition/term_over, got %v", err)
	}
	// Cancelling again in grace is still the same answer, not an error.
	if v, err := r.cancel("user:7", id); err != nil || !v.Cancelled {
		t.Fatalf("idempotent cancel in grace: %+v %v", v, err)
	}

	// A bot never cancelled whose grace has ended has nothing to cancel.
	o2, _ := r.store.Owned(context.Background(), instance.ID(id2))
	r.now = o2.Subscription.GraceUntil.Add(time.Minute)
	if _, err := r.cancel("user:8", id2); err == nil {
		t.Fatal("cancelled a lapsed subscription")
	} else if _, reason := code(err); reason != api.ReasonTermOver {
		t.Fatalf("want term_over, got %v", err)
	}
}

func TestANonRenewablePlanCanBeCancelledButNotResumed(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `update plans set renewable = false where id = 'plan_pro'`); err != nil {
		t.Skipf("cannot make the plan non-renewable here: %v", err)
	}
	id := r.buy(t, "user:7", "plan_pro", "k1", "Shop", "shop_bot")
	v, err := r.cancel("user:7", id)
	if err != nil || !v.Cancelled || v.Renewable {
		t.Fatalf("cancel on a non-renewable plan: %+v %v", v, err)
	}
	if _, err := r.resume("user:7", id); err == nil {
		t.Fatal("resumed a non-renewable plan")
	} else if c, reason := code(err); c != api.CodeFailedPrecondition || reason != api.ReasonNotRenewable {
		t.Fatalf("want not_renewable, got %v", err)
	}
}

func TestTheRenewalRunnerSkipsACancelledSubscriptionAndTakesAResumedOne(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	id := r.buy(t, "user:7", "plan_pro", "k1", "Shop", "shop_bot")
	o, _ := r.store.Owned(ctx, instance.ID(id))
	soon := o.Subscription.ExpiresAt.Add(-time.Hour)
	has := func() bool {
		due, err := r.store.DueForRenewal(ctx, soon, 24*time.Hour, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range due {
			if s.ID == o.Subscription.ID {
				return true
			}
		}
		return false
	}
	if !has() {
		t.Fatal("a live subscription near its end is not due")
	}
	if _, err := r.cancel("user:7", id); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("the runner would renew a cancelled subscription")
	}
	if _, err := r.resume("user:7", id); err != nil {
		t.Fatal(err)
	}
	if !has() {
		t.Fatal("a resumed subscription is not renewed")
	}
}

func TestAdminInstancesQueryStatusAndPaging(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	a := r.buy(t, "user:1001", "plan_pro", "a", "Alpha Shop", "alpha_bot")
	b := r.buy(t, "user:2002", "plan_free", "b", "Beta 50% off", "beta_bot")
	c := r.buy(t, "user:3003", "plan_pro", "c", "Gamma", "ga_ma")
	list := func(p creatorv1.Page) creatorv1.InstanceList {
		t.Helper()
		p.Caller = r.hub
		out, err := r.api.AdminInstances(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ids := func(l creatorv1.InstanceList) string {
		var s []string
		for _, i := range l.Items {
			s = append(s, i.ID)
		}
		return strings.Join(s, ",")
	}
	if l := list(creatorv1.Page{}); l.Total != 3 {
		t.Fatalf("unfiltered total %d", l.Total)
	}
	for name, tc := range map[string]struct {
		q    string
		want []string
	}{
		"title, any case":              {"alpha shop", []string{a}},
		"username":                     {"BETA_BOT", []string{b}},
		"owner id":                     {"2002", []string{b}},
		"owner with prefix":            {"user:3003", []string{c}},
		"instance id":                  {strings.ToUpper(c), []string{c}},
		"plan title":                   {"free", []string{b}},
		"percent literal":              {"50%", []string{b}},
		"percent alone":                {"%", []string{b}},
		"underscore is not a wildcard": {"ga_ma", []string{c}},
		"underscore alone":             {"_", []string{a, b, c}}, // only the real underscores in usernames/ids
		"no match":                     {"zzz", nil},
		"backslash":                    {`\`, nil},
	} {
		l := list(creatorv1.Page{Query: tc.q})
		got := map[string]bool{}
		for _, i := range l.Items {
			got[i.ID] = true
		}
		if name == "underscore alone" {
			// every id/username here contains an underscore
			if l.Total != 3 {
				t.Errorf("%s: total %d", name, l.Total)
			}
			continue
		}
		if len(got) != len(tc.want) || l.Total != len(tc.want) {
			t.Errorf("%s (%q): got %s total %d, want %v", name, tc.q, ids(l), l.Total, tc.want)
			continue
		}
		for _, w := range tc.want {
			if !got[w] {
				t.Errorf("%s (%q): missing %s in %s", name, tc.q, w, ids(l))
			}
		}
	}
	// A wildcard that were live would have matched Gamma for "ga_ma" and "gaXma":
	if l := list(creatorv1.Page{Query: "gaXma"}); l.Total != 0 {
		t.Errorf("underscore acted as a wildcard: %s", ids(l))
	}

	// Paging: total is the filtered total, offset and limit window it.
	p1 := list(creatorv1.Page{Limit: 2})
	p2 := list(creatorv1.Page{Limit: 2, Offset: 2})
	if p1.Total != 3 || len(p1.Items) != 2 || len(p2.Items) != 1 || p2.Total != 3 {
		t.Fatalf("paging: %d/%d total %d/%d", len(p1.Items), len(p2.Items), p1.Total, p2.Total)
	}
	if l := list(creatorv1.Page{Limit: 1000}); len(l.Items) != 3 {
		t.Fatal("an over-large limit broke the list")
	}
	if l := list(creatorv1.Page{Offset: -5}); len(l.Items) != 3 {
		t.Fatal("a negative offset broke the list")
	}
	if l := list(creatorv1.Page{Offset: 99}); len(l.Items) != 0 || l.Total != 3 {
		t.Fatalf("offset past the end: %d total %d", len(l.Items), l.Total)
	}
	if l := list(creatorv1.Page{Query: "a", Limit: 1}); l.Total != 3 || len(l.Items) != 1 {
		t.Fatalf("filtered paging: %d total %d", len(l.Items), l.Total)
	}

	// Status: every word agrees with what the row's own Health says.
	for _, status := range []string{"healthy", "unhealthy", "unknown", "stopped", "starting"} {
		l := list(creatorv1.Page{Status: status})
		for _, i := range l.Items {
			if i.Health != status {
				t.Errorf("status %s returned a %s row", status, i.Health)
			}
		}
	}
	if l := list(creatorv1.Page{Status: "healthy"}); l.Total != 3 {
		t.Fatalf("healthy total %d", l.Total)
	}
	if _, err := r.api.AdminInstances(ctx, creatorv1.Page{Caller: r.hub, Status: "bogus"}); err == nil {
		t.Fatal("a made-up status was accepted")
	} else if cd, _ := code(err); cd != api.CodeInvalidArgument {
		t.Fatalf("want invalid_argument, got %v", err)
	}
	if _, err := r.api.AdminInstances(ctx, creatorv1.Page{Caller: r.ads, Query: "x"}); err == nil {
		t.Fatal("a non-operator listed")
	}
}

// The SQL health expression must agree with the Go view for every combination
// of desired, observed and report age.
func TestHealthFilterMatchesTheViewForEveryCombination(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	id := r.buy(t, "user:1", "plan_pro", "a", "One", "one_bot")
	r.buy(t, "user:2", "plan_pro", "b", "Two", "two_bot") // always healthy: the distractor

	seen := map[string]bool{}
	for _, desired := range []string{"running", "stopped", "removed"} {
		for _, observed := range []string{"unknown", "provisioning", "running", "stopped", "failed", "gone"} {
			for _, age := range []time.Duration{0, 10 * time.Second, 5 * time.Minute, -time.Hour} {
				var at any = r.now.Add(-age)
				if age < 0 {
					at = nil // never reported
				}
				if _, err := r.store.Pool().Exec(ctx,
					`update instances set desired = $2, observed = $3, observed_at = $4 where id = $1`, id, desired, observed, at); err != nil {
					continue // the schema refuses this combination; nothing to compare
				}
				o, err := r.store.Owned(ctx, instance.ID(id))
				if err != nil {
					t.Fatal(err)
				}
				want := r.api.InstanceHealthForTest(o)
				seen[want] = true
				for _, status := range []string{"healthy", "starting", "unhealthy", "stopped", "unknown"} {
					l, err := r.api.AdminInstances(ctx, creatorv1.Page{Caller: r.hub, Status: status, Query: "one_bot"})
					if err != nil {
						t.Fatal(err)
					}
					if (l.Total == 1) != (status == want) || (len(l.Items) == 1) != (status == want) {
						t.Fatalf("desired=%s observed=%s age=%v: view says %s, status filter %s returned %d", desired, observed, age, want, status, l.Total)
					}
				}
			}
		}
	}
	for _, w := range []string{"healthy", "starting", "unhealthy", "stopped", "unknown"} {
		if !seen[w] {
			t.Errorf("the sweep never produced %q; the comparison is not covering it", w)
		}
	}
}

func TestAdminPurchasesQueryStatusAndPaging(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.buy(t, "user:1001", "plan_pro", "a", "Alpha Shop", "alpha_bot")
	r.buy(t, "user:2002", "plan_free", "b", "Beta", "beta_bot")
	r.wallet.broke = true
	if _, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: r.hub, User: "user:3003", Plan: "plan_pro", Key: "c",
		Title: "Broke 100%", Username: "broke_bot", Settings: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	list := func(p creatorv1.Page) creatorv1.PurchaseList {
		t.Helper()
		p.Caller = r.hub
		out, err := r.api.AdminPurchases(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if l := list(creatorv1.Page{}); l.Total != 3 {
		t.Fatalf("total %d", l.Total)
	}
	check := func(name string, p creatorv1.Page, total int) creatorv1.PurchaseList {
		t.Helper()
		l := list(p)
		if l.Total != total || len(l.Items) != total {
			t.Errorf("%s: total %d items %d, want %d", name, l.Total, len(l.Items), total)
		}
		return l
	}
	check("title", creatorv1.Page{Query: "alpha shop"}, 1)
	check("username", creatorv1.Page{Query: "BETA_BOT"}, 1)
	check("owner", creatorv1.Page{Query: "3003"}, 1)
	check("plan title", creatorv1.Page{Query: "free"}, 1)
	check("percent literal", creatorv1.Page{Query: "100%"}, 1)
	check("percent alone", creatorv1.Page{Query: "%"}, 1)
	check("underscore not a wildcard", creatorv1.Page{Query: "br_ke"}, 0)
	check("no match", creatorv1.Page{Query: "zzz"}, 0)
	all := list(creatorv1.Page{})
	check("purchase id", creatorv1.Page{Query: strings.ToUpper(all.Items[0].ID)}, 1)
	if l := list(creatorv1.Page{Query: all.Items[0].Instance}); all.Items[0].Instance != "" && l.Total < 1 {
		t.Errorf("instance id did not match")
	}

	completed := check("completed", creatorv1.Page{Status: "completed"}, 2)
	for _, p := range completed.Items {
		if p.State != "completed" {
			t.Errorf("state %s in a completed list", p.State)
		}
	}
	for _, s := range []string{"refused", "failed"} {
		if l := list(creatorv1.Page{Status: s}); l.Total > 1 {
			t.Errorf("%s total %d", s, l.Total)
		}
	}
	check("status and query", creatorv1.Page{Status: "completed", Query: "beta"}, 1)
	check("status excludes", creatorv1.Page{Status: "completed", Query: "broke"}, 0)
	if _, err := r.api.AdminPurchases(ctx, creatorv1.Page{Caller: r.hub, Status: "nonsense"}); err == nil {
		t.Fatal("a made-up purchase state was accepted")
	}

	p1 := list(creatorv1.Page{Limit: 2})
	p2 := list(creatorv1.Page{Limit: 2, Offset: 2})
	if p1.Total != 3 || len(p1.Items) != 2 || len(p2.Items) != 1 {
		t.Fatalf("paging: %d %d total %d", len(p1.Items), len(p2.Items), p1.Total)
	}
	if p1.Items[0].ID == p2.Items[0].ID || p1.Items[1].ID == p2.Items[0].ID {
		t.Fatal("pages overlap")
	}
	if l := list(creatorv1.Page{Limit: 500, Offset: -1}); len(l.Items) != 3 {
		t.Fatal("bounds broke the list")
	}
}

func TestAdminTopupsPagingAndQuery(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	mk := func(user, ref string) creatorv1.Topup {
		tp, err := r.api.Topup(ctx, creatorv1.TopupRequest{Caller: r.hub, User: user, Amount: creatorv1.Money{Asset: "TON", Minor: 1_000_000_000}, Method: "card", Reference: ref})
		if err != nil {
			t.Fatal(err)
		}
		return tp
	}
	first := mk("user:555", "RCPT-100%")
	for i := 0; i < 4; i++ {
		mk("user:777", "plain-"+string(rune('a'+i)))
	}
	if _, err := r.api.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: first.ID, Approve: false, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	list := func(q creatorv1.TopupsRequest) creatorv1.TopupList {
		t.Helper()
		q.Caller = r.hub
		out, err := r.api.AdminTopups(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if l := list(creatorv1.TopupsRequest{}); len(l.Items) != 5 {
		t.Fatalf("default list %d", len(l.Items))
	}
	if l := list(creatorv1.TopupsRequest{PendingOnly: true}); len(l.Items) != 4 {
		t.Fatalf("pending only %d", len(l.Items))
	}
	if l := list(creatorv1.TopupsRequest{Query: "555"}); len(l.Items) != 1 || l.Items[0].ID != first.ID {
		t.Fatalf("by user: %+v", l)
	}
	if l := list(creatorv1.TopupsRequest{Query: "rcpt-100%"}); len(l.Items) != 1 {
		t.Fatalf("by reference with a percent: %+v", l)
	}
	if l := list(creatorv1.TopupsRequest{Query: "%"}); len(l.Items) != 1 {
		t.Fatalf("a bare percent matched %d, should only match the reference that contains one", len(l.Items))
	}
	if l := list(creatorv1.TopupsRequest{Query: "plain_"}); len(l.Items) != 0 {
		t.Fatalf("underscore acted as a wildcard: %d", len(l.Items))
	}
	if l := list(creatorv1.TopupsRequest{Query: "PLAIN", PendingOnly: true}); len(l.Items) != 4 {
		t.Fatalf("query and pending: %d", len(l.Items))
	}
	p1 := list(creatorv1.TopupsRequest{Limit: 2})
	p2 := list(creatorv1.TopupsRequest{Limit: 2, Offset: 2})
	p3 := list(creatorv1.TopupsRequest{Limit: 2, Offset: 4})
	if len(p1.Items) != 2 || len(p2.Items) != 2 || len(p3.Items) != 1 {
		t.Fatalf("paging: %d %d %d", len(p1.Items), len(p2.Items), len(p3.Items))
	}
	// The total is the filtered count, the same on every page.
	if p1.Total != 5 || p3.Total != 5 {
		t.Fatalf("total %d / %d, want 5 on every page", p1.Total, p3.Total)
	}
	if l := list(creatorv1.TopupsRequest{Limit: 2, PendingOnly: true}); l.Total != 4 {
		t.Fatalf("filtered total %d, want 4", l.Total)
	}
	if p1.Items[0].State != "pending" || p3.Items[0].ID != first.ID {
		t.Fatal("pending requests no longer come first across pages")
	}
	if l := list(creatorv1.TopupsRequest{Limit: 9999, Offset: -3}); len(l.Items) != 5 {
		t.Fatal("bounds broke the list")
	}
	if _, err := r.api.AdminTopups(ctx, creatorv1.TopupsRequest{Caller: r.ads}); err == nil {
		t.Fatal("a non-operator listed top-ups")
	}
}
