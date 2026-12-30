package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/panel/internal/console"
)

const tagA = "t_0123456789ab"

// tgTagFake adds the tag methods to tgFake.
type tgTagFake struct {
	*tgFake
	saved   []console.TGTagSave
	login   []console.TGLoginStart
	assigns [][]string
}

func (f *tgTagFake) TGLoginStart(ctx context.Context, a int64, in console.TGLoginStart) (tgagentv1.LoginReply, error) {
	f.login = append(f.login, in)
	return f.tgFake.TGLoginStart(ctx, a, in)
}
func (f *tgTagFake) TGTags(_ context.Context, a int64) (tgagentv1.TagsReply, error) {
	f.rec(a, "tags")
	return tgagentv1.TagsReply{Tags: []tgagentv1.TagInfo{{ID: tagA, Name: "x", Version: 1}}}, nil // nil slices: the hub must answer []
}
func (f *tgTagFake) TGTagSave(_ context.Context, a int64, in console.TGTagSave) (tgagentv1.TagReply, error) {
	f.rec(a, "tag.save")
	f.saved = append(f.saved, in)
	if in.Name == "dup" {
		return tgagentv1.TagReply{}, errorsv1.New(errorsv1.CodeConflict, "a tag with this name exists").WithReason(tgagentv1.ReasonTagNameTaken)
	}
	return tgagentv1.TagReply{Tag: tgagentv1.TagInfo{ID: tagA, Name: in.Name, Version: in.Version + 1}}, nil
}
func (f *tgTagFake) TGTagDelete(_ context.Context, a int64, id string, v int) (tgagentv1.TagDeleteReply, error) {
	f.rec(a, "tag.delete:"+id)
	if v == 9 {
		return tgagentv1.TagDeleteReply{}, errorsv1.New(errorsv1.CodeConflict, "changed").WithReason(tgagentv1.ReasonVersionConflict)
	}
	return tgagentv1.TagDeleteReply{Deleted: true, Accounts: 2}, nil
}
func (f *tgTagFake) TGAccountTags(_ context.Context, a int64, accts, add, remove []string) (tgagentv1.AccountTagsReply, error) {
	f.rec(a, "account.tags")
	f.assigns = append(f.assigns, append(append([]string{}, accts...), add...))
	return tgagentv1.AccountTagsReply{}, nil
}
func (f *tgTagFake) TGJoinRetry(_ context.Context, a int64, id string, chat int64, acct string) (tgagentv1.JoinRetryReply, error) {
	f.rec(a, "join.retry:"+id)
	return tgagentv1.JoinRetryReply{Requeued: 3}, nil
}

func tagHarness(t *testing.T) (*harness, *tgTagFake) {
	h, f := tgHarness(t)
	tf := &tgTagFake{tgFake: f}
	h.h.cfg.Console = tf
	return h, tf
}

const tagBase = "/api/admin/tg-tags"

var tagRoutes = []struct{ m, p, body string }{
	{"GET", tagBase, ""},
	{"POST", tagBase + "/save", `{"name":"a","version":0,"policy":{"write_allow":[],"callers":[]},"groups":[{"chat_id":-100,"inviter":"main"}]}`},
	{"POST", tagBase + "/accounts", `{"accounts":["a","b"],"add":["` + tagA + `"]}`},
	{"POST", tagBase + "/" + tagA + "/delete", `{"version":1}`},
	{"POST", tagBase + "/" + tagA + "/retry", `{"chat_id":-100,"account":"a"}`},
}

func TestTGTagRoutesHaveTheSameProtectionAsTGAccounts(t *testing.T) {
	h, f := tagHarness(t)
	customer, operator, owner := h.login(100), h.login(901), h.login(900)
	for _, r := range tagRoutes {
		if w := h.do(r.m, r.p, nil, origin, r.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", r.m, r.p, w.Code)
		}
		if w := h.do(r.m, r.p, customer, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("customer %s %s: %d", r.m, r.p, w.Code)
		}
		// A platform admin who is not a TG owner: 403, and nothing reaches tgagent.
		if w := h.do(r.m, r.p, operator, origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("operator who is not an owner %s %s: %d %s", r.m, r.p, w.Code, w.Body.String())
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("a refused session reached tgagent: %v", f.calls)
	}
	for _, r := range tagRoutes {
		if w := h.do(r.m, r.p, owner, origin, r.body); w.Code != http.StatusOK {
			t.Fatalf("owner %s %s: %d %s", r.m, r.p, w.Code, w.Body.String())
		}
	}
	n := len(f.calls)
	for _, r := range tagRoutes {
		if r.m != "POST" {
			continue
		}
		if w := h.do(r.m, r.p, owner, map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin %s: %d", r.p, w.Code)
		}
	}
	if len(f.calls) != n {
		t.Fatal("a cross-origin write reached tgagent")
	}
	// An owner who is no platform admin is refused too.
	h.h.cfg.TGAccountOwners = []int64{900, 555}
	for _, r := range tagRoutes {
		if w := h.do(r.m, r.p, h.login(555), origin, r.body); w.Code != http.StatusForbidden {
			t.Fatalf("owner without admin %s: %d", r.p, w.Code)
		}
	}
}

func TestTGTagRoutesAre501WhenOffOrUnsupported(t *testing.T) {
	h, f := tagHarness(t)
	h.h.cfg.TGAccountOwners = nil
	for _, r := range tagRoutes {
		expect(t, h.do(r.m, r.p, h.login(900), origin, r.body), http.StatusNotImplemented)
	}
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
	// A console with tg-accounts but without tags (an older one) answers 501 on the tag routes only.
	h2, _ := tgHarness(t)
	for _, r := range tagRoutes {
		expect(t, h2.do(r.m, r.p, h2.login(900), origin, r.body), http.StatusNotImplemented)
	}
	expect(t, h2.do("GET", tgBase, h2.login(900), nil, ""), http.StatusOK)
}

func TestTGTagActorIsTheSessionNotTheBody(t *testing.T) {
	h, f := tagHarness(t)
	owner := h.login(900)
	hostile := func(b string) string {
		return strings.Replace(b, "{", `{"actor":1,"caller":{"service_id":"x","service_key":"y"},"admin":{"actor":2},`, 1)
	}
	for _, r := range tagRoutes {
		body := r.body
		if r.m == "POST" {
			body = hostile(body)
		}
		expect(t, h.do(r.m, r.p, owner, origin, body), 200)
	}
	if len(f.actors) != len(tagRoutes) {
		t.Fatalf("%v", f.calls)
	}
	for i, a := range f.actors {
		if a != 900 {
			t.Fatalf("%s ran as %d", f.calls[i], a)
		}
	}
}

func TestTGTagReplyShapesAndErrors(t *testing.T) {
	h, f := tagHarness(t)
	owner := h.login(900)
	w := h.do("GET", tagBase, owner, nil, "")
	for _, want := range []string{`"groups":[]`, `"accounts":[]`, `"write_allow":[]`, `"callers":[]`, `"version":1`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s lacks %s", w.Body.String(), want)
		}
	}
	w = h.do("POST", tagBase+"/save", owner, origin, `{"name":"dup","policy":{"write_allow":["@x"]}}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"reason":"tag_name_taken"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got := f.saved[len(f.saved)-1]; got.Groups == nil || got.Policy.Callers == nil {
		t.Fatalf("nil slices must reach the daemon as empty: %+v", got)
	}
	w = h.do("POST", tagBase+"/"+tagA+"/delete", owner, origin, `{"version":9}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"reason":"version_conflict"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	w = h.do("POST", tagBase+"/"+tagA+"/retry", owner, origin, `{}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"requeued":3`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestTGTagValidation(t *testing.T) {
	h, f := tagHarness(t)
	owner := h.login(900)
	bad := []struct{ p, body string }{
		{"/save", `{"name":"","version":0}`},
		{"/save", `{"name":"` + strings.Repeat("x", 33) + `","version":0}`},
		{"/save", `{"id":"nope","version":1,"name":"a"}`},
		{"/save", `{"id":"` + tagA + `","version":0,"name":"a"}`},
		{"/save", `{"name":"a","version":5}`},
		{"/save", `{"name":"a","groups":[{"chat_id":5,"inviter":"main"}]}`},
		{"/save", `{"name":"a","groups":[{"chat_id":-5,"inviter":"Bad Name"}]}`},
		{"/save", `{"name":"a","groups":[{"chat_id":-5,"inviter":"m"},{"chat_id":-5,"inviter":"m"}]}`},
		{"/save", `{"name":"a","policy":{"max_new_recipients_per_day":5000}}`},
		{"/save", `{"name":"a","policy":{"write_allow":["a\nb"]}}`},
		{"/accounts", `{"accounts":[],"add":["` + tagA + `"]}`},
		{"/accounts", `{"accounts":["a"]}`},
		{"/accounts", `{"accounts":["A b"],"add":["` + tagA + `"]}`},
		{"/accounts", `{"accounts":["a"],"add":["zzz"]}`},
		{"/accounts", `{"accounts":["a","a"],"add":["` + tagA + `"]}`},
		{"/" + tagA + "/delete", `{"version":0}`},
		{"/not-an-id/delete", `{"version":1}`},
		{"/" + tagA + "/retry", `{"chat_id":7}`},
		{"/" + tagA + "/retry", `{"account":"A b"}`},
	}
	for _, c := range bad {
		if w := h.do("POST", tagBase+c.p, owner, origin, c.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", c.p, c.body, w.Code, w.Body.String())
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("invalid input reached tgagent: %v", f.calls)
	}
}

func TestTGLoginStartCarriesTagsAndRejectsBadOnes(t *testing.T) {
	h, f := tagHarness(t)
	owner := h.login(900)
	ok := `{"name":"main","api_id":1,"api_hash":"h","method":"qr","tags":["` + tagA + `"]}`
	expect(t, h.do("POST", tgBase+"/login/start", owner, origin, ok), 200)
	if len(f.login) != 1 || len(f.login[0].Tags) != 1 || f.login[0].Tags[0] != tagA {
		t.Fatalf("%+v", f.login)
	}
	// Without tags nothing changes.
	expect(t, h.do("POST", tgBase+"/login/start", owner, origin, `{"name":"main","api_id":1,"api_hash":"h","method":"qr"}`), 200)
	if len(f.login[1].Tags) != 0 {
		t.Fatalf("%+v", f.login[1])
	}
	for _, tags := range []string{`["bad"]`, `["` + tagA + `","` + tagA + `"]`} {
		expect(t, h.do("POST", tgBase+"/login/start", owner, origin, `{"name":"main","api_id":1,"api_hash":"h","method":"qr","tags":`+tags+`}`), 400)
	}
	if len(f.login) != 2 {
		t.Fatal("a bad request reached tgagent")
	}
}
