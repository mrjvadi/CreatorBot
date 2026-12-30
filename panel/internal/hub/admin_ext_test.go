package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/mrjvadi/panel/internal/console"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// listFake is a console that supports search and filters and records what it
// was asked.
type listFake struct {
	*fakeConsole
	inst, purch, top []console.AdminQuery
	decided          int
}

func (f *listFake) AdminInstancesQ(_ context.Context, q console.AdminQuery) (creatorv1.InstanceList, error) {
	f.inst = append(f.inst, q)
	return creatorv1.InstanceList{Items: []creatorv1.Instance{}, Total: 42}, nil
}
func (f *listFake) AdminPurchasesQ(_ context.Context, q console.AdminQuery) (creatorv1.PurchaseList, error) {
	f.purch = append(f.purch, q)
	return creatorv1.PurchaseList{Items: []creatorv1.Purchase{}, Total: 7}, nil
}

// 450 top-ups: every third one rejected, the rest approved, plus 2 pending.
func (f *listFake) AdminTopupsQ(_ context.Context, q console.AdminQuery) (creatorv1.TopupList, error) {
	f.top = append(f.top, q)
	var all []creatorv1.Topup
	for i := 0; i < 450; i++ {
		st := "approved"
		if i%3 == 0 {
			st = "rejected"
		}
		all = append(all, creatorv1.Topup{ID: int64(i + 1), State: st})
	}
	if q.PendingOnly {
		all = []creatorv1.Topup{{ID: 1001, State: "pending"}, {ID: 1002, State: "pending"}}
	}
	end := min(len(all), q.Offset+q.Limit)
	start := min(q.Offset, end)
	return creatorv1.TopupList{Items: all[start:end], Total: len(all)}, nil
}

func listHarness(t *testing.T) (*harness, *listFake) {
	h, fc, _ := consoleHarness(t)
	lf := &listFake{fakeConsole: fc}
	h.h.cfg.Console = lf
	return h, lf
}

func TestAdminListParamsAreClampedAndPassedThrough(t *testing.T) {
	h, lf := listHarness(t)
	a := h.login(900)

	w := h.do("GET", "/api/admin/instances?q=%20Shop%20&status=unhealthy&limit=5&offset=10", a, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"total":42`) {
		t.Fatal(w.Body.String())
	}
	if g := lf.inst[0]; g.Query != "Shop" || g.Status != "unhealthy" || g.Limit != 5 || g.Offset != 10 {
		t.Fatalf("got %+v", g)
	}

	// limit too big / negative offset / absurd query / "all" status
	long := strings.Repeat("ب", 500)
	expect(t, h.do("GET", "/api/admin/instances?limit=9999&offset=-4&status=all&q="+long, a, nil, ""), 200)
	if g := lf.inst[1]; g.Limit != 50 || g.Offset != 0 || g.Status != "" || len([]rune(g.Query)) != maxQueryRunes {
		t.Fatalf("got %+v (%d runes)", g, len([]rune(g.Query)))
	}
	expect(t, h.do("GET", "/api/admin/instances?offset=99999999999", a, nil, ""), 200)
	if lf.inst[2].Offset != maxOffset {
		t.Fatalf("offset %d", lf.inst[2].Offset)
	}

	// unknown states are refused, never passed on
	expect(t, h.do("GET", "/api/admin/instances?status=bogus", a, nil, ""), http.StatusBadRequest)
	expect(t, h.do("GET", "/api/admin/purchases?status=healthy", a, nil, ""), http.StatusBadRequest)
	if len(lf.inst) != 3 || len(lf.purch) != 0 {
		t.Fatal("a refused request reached the service")
	}

	expect(t, h.do("GET", "/api/admin/purchases?status=failed&q=user:9&limit=20", a, nil, ""), 200)
	if g := lf.purch[0]; g.Status != "failed" || g.Query != "user:9" || g.Limit != 20 {
		t.Fatalf("got %+v", g)
	}

	// not for customers
	expect(t, h.do("GET", "/api/admin/instances?q=x", h.login(100), nil, ""), http.StatusForbidden)
}

func TestAdminTopupsFilters(t *testing.T) {
	h, lf := listHarness(t)
	a := h.login(900)

	var out creatorv1.TopupList
	get := func(path string) {
		w := h.do("GET", path, a, nil, "")
		expect(t, w, 200)
		out = creatorv1.TopupList{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}

	// the old switch still works
	get("/api/admin/topups?pending=1")
	if !lf.top[0].PendingOnly || out.Total != 2 {
		t.Fatalf("%+v %+v", lf.top[0], out)
	}
	get("/api/admin/topups?status=pending&q=ref-1")
	if !lf.top[1].PendingOnly || lf.top[1].Query != "ref-1" {
		t.Fatalf("%+v", lf.top[1])
	}

	// rejected: 150 of 450, paged 20 at a time, only rejected rows
	get("/api/admin/topups?status=rejected&limit=20&offset=20")
	if out.Total != 150 || len(out.Items) != 20 {
		t.Fatalf("total %d items %d", out.Total, len(out.Items))
	}
	for _, x := range out.Items {
		if x.State != "rejected" {
			t.Fatal(fmt.Sprint("leaked ", x.State))
		}
	}
	// past the end
	get("/api/admin/topups?status=approved&limit=50&offset=5000")
	if len(out.Items) != 0 || out.Total != 300 {
		t.Fatalf("total %d items %d", out.Total, len(out.Items))
	}
	// all
	get("/api/admin/topups?status=all&limit=10")
	if lf.top[len(lf.top)-1].PendingOnly || len(out.Items) != 10 {
		t.Fatal("all must not be pending-only")
	}
	expect(t, h.do("GET", "/api/admin/topups?status=weird", a, nil, ""), http.StatusBadRequest)
}

// A console without the search interface still serves the plain lists.
func TestAdminListsFallBack(t *testing.T) {
	h, _, _ := consoleHarness(t)
	a := h.login(900)
	expect(t, h.do("GET", "/api/admin/instances?q=x&status=healthy", a, nil, ""), 200)
	expect(t, h.do("GET", "/api/admin/purchases?q=x", a, nil, ""), 200)
	expect(t, h.do("GET", "/api/admin/topups?status=rejected", a, nil, ""), 200)
}

type depFake struct {
	*listFake
	got []console.DepositQuery
}

func (f *depFake) AdminDeposits(_ context.Context, q console.DepositQuery) (creatorv1.DepositList, error) {
	f.got = append(f.got, q)
	return creatorv1.DepositList{Items: []creatorv1.Deposit{{Hash: "ab", Outcome: "no_memo"}}, Total: 1, Watching: true}, nil
}

func TestAdminDepositsIsOperatorOnlyValidatedAndReadOnly(t *testing.T) {
	h, lf := listHarness(t)
	df := &depFake{listFake: lf}
	h.h.cfg.Console = df
	a := h.login(900)

	w := h.do("GET", "/api/admin/deposits?status=not_credited&q=%20TP-ab%20&limit=7&offset=3", a, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"watching":true`) {
		t.Fatal(w.Body.String())
	}
	if g := df.got[0]; g.Outcome != "not_credited" || g.Query != "TP-ab" || g.Limit != 7 || g.Offset != 3 {
		t.Fatalf("got %+v", g)
	}
	if w := h.do("GET", "/api/admin/deposits", a, nil, ""); w.Code != 200 || df.got[1].Outcome != "" {
		t.Fatalf("no filter: %d %+v", w.Code, df.got[1])
	}
	if w := h.do("GET", "/api/admin/deposits?status=nonsense", a, nil, ""); w.Code != 400 {
		t.Fatalf("unknown outcome: %d", w.Code)
	}
	if w := h.do("POST", "/api/admin/deposits", a, nil, ""); w.Code == 200 {
		t.Fatal("the deposit list accepts writes")
	}
	// Not an operator: refused before anything is asked.
	n := len(df.got)
	if w := h.do("GET", "/api/admin/deposits", nil, nil, ""); w.Code == 200 {
		t.Fatal("anonymous read")
	}
	if len(df.got) != n {
		t.Fatal("creator was asked for an anonymous caller")
	}
	// A console without the lister answers 501.
	h.h.cfg.Console = lf
	if w := h.do("GET", "/api/admin/deposits", a, nil, ""); w.Code != 501 {
		t.Fatalf("no lister: %d", w.Code)
	}
}
