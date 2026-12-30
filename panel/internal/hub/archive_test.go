package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

// archiveFake answers like mediaarchive's admin subjects as far as the hub
// cares: it records what each call carried, the actor above all.
type archiveFake struct {
	*fakeConsole
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *archiveFake) rec(actor int64, call string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("%s|%d|%v", call, actor, args))
	return f.err
}

func (f *archiveFake) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

func (f *archiveFake) ArchiveSources(_ context.Context, r archivev1.SourcesRequest) (archivev1.SourcesReply, error) {
	return archivev1.SourcesReply{}, f.rec(r.Actor, "sources") // nil slice: the hub answers []
}
func (f *archiveFake) ArchiveSourceSave(_ context.Context, r archivev1.SourceSaveRequest) (archivev1.SourceReply, error) {
	return archivev1.SourceReply{}, f.rec(r.Actor, "save", r.ID, r.Handle, r.Account, r.RatePerMin)
}
func (f *archiveFake) ArchiveSourceState(_ context.Context, r archivev1.SourceStateRequest) (archivev1.SourceReply, error) {
	return archivev1.SourceReply{}, f.rec(r.Actor, "state", r.ID, r.State)
}
func (f *archiveFake) ArchiveBackfill(_ context.Context, r archivev1.BackfillRequest) (archivev1.SourceReply, error) {
	return archivev1.SourceReply{}, f.rec(r.Actor, "backfill", r.ID, r.UntilID, r.Off)
}
func (f *archiveFake) ArchiveItems(_ context.Context, r archivev1.ItemsRequest) (archivev1.ItemsReply, error) {
	return archivev1.ItemsReply{}, f.rec(r.Actor, "items", r.SourceID, r.State, r.Reason, r.Limit, r.Offset)
}
func (f *archiveFake) ArchiveItemRetry(_ context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archivev1.ItemReply{}, f.rec(r.Actor, "retry", r.ItemID)
}
func (f *archiveFake) ArchiveItemsReprocess(_ context.Context, r archivev1.ReprocessRequest) (archivev1.ReprocessReply, error) {
	return archivev1.ReprocessReply{Queued: 2}, f.rec(r.Actor, "reprocess", r.SourceID)
}
func (f *archiveFake) ArchiveReviews(_ context.Context, r archivev1.ReviewsRequest) (archivev1.ItemsReply, error) {
	return archivev1.ItemsReply{}, f.rec(r.Actor, "reviews", r.Limit, r.Offset)
}
func (f *archiveFake) ArchiveReviewFix(_ context.Context, r archivev1.ReviewFixRequest) (archivev1.ItemReply, error) {
	return archivev1.ItemReply{}, f.rec(r.Actor, "fix", r.ItemID, r.Meta)
}
func (f *archiveFake) ArchiveReviewApprove(_ context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archivev1.ItemReply{}, f.rec(r.Actor, "approve", r.ItemID)
}
func (f *archiveFake) ArchiveReviewReject(_ context.Context, r archivev1.ItemRequest) (archivev1.ItemReply, error) {
	return archivev1.ItemReply{}, f.rec(r.Actor, "reject", r.ItemID)
}
func (f *archiveFake) ArchiveAssets(_ context.Context, r archivev1.AssetsRequest) (archivev1.AssetsReply, error) {
	return archivev1.AssetsReply{}, f.rec(r.Actor, "assets", r.Query, r.State)
}
func (f *archiveFake) ArchiveWithdraw(_ context.Context, r archivev1.WithdrawRequest) (archivev1.WithdrawReply, error) {
	return archivev1.WithdrawReply{Changed: true}, f.rec(r.Actor, "withdraw", r.Asset, r.Reason)
}
func (f *archiveFake) ArchiveReviewGroups(_ context.Context, r archivev1.ReviewGroupsRequest) (archivev1.ReviewGroupsReply, error) {
	return archivev1.ReviewGroupsReply{}, f.rec(r.Actor, "review-groups", r.Limit, r.Offset)
}
func (f *archiveFake) ArchiveGroupFix(_ context.Context, r archivev1.GroupFixRequest) (archivev1.GroupFixReply, error) {
	return archivev1.GroupFixReply{}, f.rec(r.Actor, "group-fix", r.GroupKey, r.Title, r.Kind, r.Year)
}
func (f *archiveFake) ArchiveGroupApprove(_ context.Context, r archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error) {
	return archivev1.GroupDecideReply{}, f.rec(r.Actor, "group-approve", r.GroupKey, r.ItemIDs, r.All)
}
func (f *archiveFake) ArchiveGroupReject(_ context.Context, r archivev1.GroupDecideRequest) (archivev1.GroupDecideReply, error) {
	return archivev1.GroupDecideReply{}, f.rec(r.Actor, "group-reject", r.GroupKey, r.ItemIDs, r.All)
}
func (f *archiveFake) ArchiveAssetGroups(_ context.Context, r archivev1.AssetGroupsRequest) (archivev1.AssetGroupsReply, error) {
	return archivev1.AssetGroupsReply{}, f.rec(r.Actor, "asset-groups", r.Query, r.State)
}
func (f *archiveFake) ArchiveStats(_ context.Context, r archivev1.StatsRequest) (archivev1.StatsReply, error) {
	return archivev1.StatsReply{}, f.rec(r.Actor, "stats")
}

func archiveHarness(t *testing.T) (*harness, *archiveFake) {
	h, fc, _ := consoleHarness(t)
	af := &archiveFake{fakeConsole: fc}
	h.h.cfg.Console = af
	return h, af
}

var archiveRoutes = []struct{ m, p, body string }{
	{"GET", "/api/admin/archive/sources", ""},
	{"POST", "/api/admin/archive/sources/save", `{"handle":"@Hollywood_Ar","account":"acc-test-1","rate_per_min":6}`},
	{"POST", "/api/admin/archive/sources/3/state", `{"state":"paused"}`},
	{"POST", "/api/admin/archive/sources/3/backfill", `{"until_id":120}`},
	{"GET", "/api/admin/archive/stats", ""},
	{"GET", "/api/admin/archive/items?state=failed", ""},
	{"POST", "/api/admin/archive/items/9/retry", `{}`},
	{"POST", "/api/admin/archive/items/reprocess", `{"source_id":3}`},
	{"GET", "/api/admin/archive/reviews", ""},
	{"POST", "/api/admin/archive/reviews/9/fix", `{"meta":{"kind":"series","title":"Dark","season":2,"episode":4}}`},
	{"POST", "/api/admin/archive/reviews/9/approve", `{}`},
	{"POST", "/api/admin/archive/reviews/9/reject", `{}`},
	{"GET", "/api/admin/archive/assets?q=dark", ""},
	{"POST", "/api/admin/archive/assets/withdraw", `{"asset":"a1","reason":"copyright claim"}`},
	{"GET", "/api/admin/archive/review-groups", ""},
	{"POST", "/api/admin/archive/review-groups/fix", `{"group_key":"s|dark","title":"Dark","year":2017}`},
	{"POST", "/api/admin/archive/review-groups/approve", `{"group_key":"s|dark","item_ids":[3,4]}`},
	{"POST", "/api/admin/archive/review-groups/reject", `{"group_key":"s|dark","all":true}`},
	{"GET", "/api/admin/archive/asset-groups?q=dark", ""},
}

func TestArchiveRoutesAreOperatorOnlyAndNameTheOperatorFromTheSession(t *testing.T) {
	h, af := archiveHarness(t)
	for _, r := range archiveRoutes {
		af.calls = nil
		if w := h.do(r.m, r.p, h.login(100), origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s: %d", r.p, w.Code)
		}
		if w := h.do(r.m, r.p, nil, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d", r.p, w.Code)
		}
		if len(af.calls) != 0 {
			t.Fatalf("a refused caller reached the archive: %v", af.calls)
		}
		body := r.body
		if body != "" { // a browser trying to name itself
			body = strings.TrimSuffix(body, "}") + `,"actor":1}`
		}
		expect(t, h.do(r.m, r.p, h.login(900), origin, body), 200)
		if !strings.Contains(af.last(), "|900|") {
			t.Fatalf("%s: actor is not the session's: %s", r.p, af.last())
		}
	}
}

func TestArchiveWritesNeedTheSameOrigin(t *testing.T) {
	h, af := archiveHarness(t)
	w := h.do("POST", "/api/admin/archive/items/9/retry", h.login(900), map[string]string{"Origin": "https://evil.example"}, `{}`)
	expect(t, w, http.StatusForbidden)
	if len(af.calls) != 0 {
		t.Fatalf("a cross-site write reached the archive: %v", af.calls)
	}
}

func TestArchiveFieldsAreCheckedBeforeTheService(t *testing.T) {
	h, af := archiveHarness(t)
	a := h.login(900)
	for name, c := range map[string][3]string{
		"handle without @":   {"POST", "/api/admin/archive/sources/save", `{"handle":"Hollywood_Ar","account":"acc-test-1","rate_per_min":6}`},
		"rate out of range":  {"POST", "/api/admin/archive/sources/save", `{"handle":"@x_chan","account":"acc-test-1","rate_per_min":99}`},
		"bad account":        {"POST", "/api/admin/archive/sources/save", `{"handle":"@x_chan","account":"a b","rate_per_min":5}`},
		"unknown state":      {"POST", "/api/admin/archive/sources/3/state", `{"state":"gone"}`},
		"bad source id":      {"POST", "/api/admin/archive/sources/x/state", `{"state":"paused"}`},
		"negative until":     {"POST", "/api/admin/archive/sources/3/backfill", `{"until_id":-1}`},
		"unknown item state": {"GET", "/api/admin/archive/items?state=weird", ""},
		"bad reason filter":  {"GET", "/api/admin/archive/items?reason=A%20B", ""},
		"bad item id":        {"POST", "/api/admin/archive/items/0/retry", `{}`},
		"fix: no title":      {"POST", "/api/admin/archive/reviews/9/fix", `{"meta":{"kind":"film","title":"  "}}`},
		"fix: bad kind":      {"POST", "/api/admin/archive/reviews/9/fix", `{"meta":{"kind":"clip","title":"x"}}`},
		"withdraw: no why":   {"POST", "/api/admin/archive/assets/withdraw", `{"asset":"a1","reason":" "}`},
		"withdraw: long why": {"POST", "/api/admin/archive/assets/withdraw", `{"asset":"a1","reason":"` + strings.Repeat("x", 201) + `"}`},
		"assets: bad state":  {"GET", "/api/admin/archive/assets?state=gone", ""},
		"group fix: nothing": {"POST", "/api/admin/archive/review-groups/fix", `{"group_key":"s|dark"}`},
		"group fix: kind":    {"POST", "/api/admin/archive/review-groups/fix", `{"group_key":"s|dark","kind":"clip"}`},
		"approve: neither":   {"POST", "/api/admin/archive/review-groups/approve", `{"group_key":"s|dark"}`},
		"approve: both":      {"POST", "/api/admin/archive/review-groups/approve", `{"group_key":"s|dark","all":true,"item_ids":[1]}`},
		"reject: no key":     {"POST", "/api/admin/archive/review-groups/reject", `{"all":true}`},
		"groups: bad state":  {"GET", "/api/admin/archive/asset-groups?state=gone", ""},
	} {
		expect(t, h.do(c[0], c[1], a, origin, c[2]), http.StatusBadRequest)
		if len(af.calls) != 0 {
			t.Fatalf("%s reached the archive: %v", name, af.calls)
		}
	}
}

func TestArchiveListsAnswerEmptyArraysNotNull(t *testing.T) {
	h, _ := archiveHarness(t)
	a := h.login(900)
	for p, field := range map[string]string{
		"/api/admin/archive/sources": "sources", "/api/admin/archive/items": "items",
		"/api/admin/archive/reviews": "items", "/api/admin/archive/assets": "items",
		"/api/admin/archive/review-groups": "groups", "/api/admin/archive/asset-groups": "groups",
	} {
		w := h.do("GET", p, a, origin, "")
		expect(t, w, 200)
		var got map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || string(got[field]) != "[]" {
			t.Fatalf("%s: %s", p, w.Body.String())
		}
	}
}

func TestAnUnreachableArchiveIsReportedAsUnavailable(t *testing.T) {
	h, af := archiveHarness(t)
	af.err = errorsv1.New(errorsv1.CodeUnavailable, "nobody answers")
	w := h.do("GET", "/api/admin/archive/sources", h.login(900), origin, "")
	expect(t, w, http.StatusServiceUnavailable)
	if !strings.Contains(w.Body.String(), `"code":"unavailable"`) {
		t.Fatalf("the page cannot tell it is down: %s", w.Body.String())
	}
}

func TestAConsoleWithoutAnArchiveAnswersNotImplemented(t *testing.T) {
	h, _, _ := consoleHarness(t)
	expect(t, h.do("GET", "/api/admin/archive/stats", h.login(900), origin, ""), http.StatusNotImplemented)
}
