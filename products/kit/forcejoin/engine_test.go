package forcejoin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/forcejoin"
	"github.com/mrjvadi/products/kit/membership"
)

const user = int64(7)

type members struct {
	v     map[int64]membership.Verdict
	asked int
}

func (m *members) Check(_ context.Context, chat, _ int64) membership.Result {
	m.asked++
	v, ok := m.v[chat]
	if !ok {
		v = membership.Unknown
	}
	return membership.Result{Verdict: v}
}

type requests struct {
	rows map[[2]int64]bool // -> joined
	err  error
}

func (r *requests) JoinRequest(_ context.Context, chat, u int64) (bool, bool, error) {
	joined, ok := r.rows[[2]int64{chat, u}]
	return ok, joined, r.err
}
func (r *requests) AddJoinRequest(_ context.Context, chat, u int64, _ time.Time) error {
	r.rows[[2]int64{chat, u}] = false
	return r.err
}
func (r *requests) MarkRequestJoined(_ context.Context, chat, u int64) error {
	if _, ok := r.rows[[2]int64{chat, u}]; ok {
		r.rows[[2]int64{chat, u}] = true
	}
	return r.err
}
func (r *requests) DropJoinRequest(_ context.Context, chat, u int64) error {
	delete(r.rows, [2]int64{chat, u})
	return r.err
}

type rig struct {
	m     *members
	r     *requests
	now   time.Time
	warns int
	e     *forcejoin.Engine
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := &rig{m: &members{v: map[int64]membership.Verdict{}}, r: &requests{rows: map[[2]int64]bool{}}, now: time.Unix(1000, 0)}
	e, err := forcejoin.New(forcejoin.Config{Members: g.m, Requests: g.r, CacheFor: time.Minute, Now: func() time.Time { return g.now },
		Unverifiable: func(context.Context, forcejoin.Item) { g.warns++ }})
	if err != nil {
		t.Fatal(err)
	}
	g.e = e
	return g
}

func (g *rig) check(items ...forcejoin.Item) forcejoin.Result {
	return g.e.Check(context.Background(), user, items, forcejoin.CheckOptions{Warn: true})
}

func TestOnlyADefiniteYesOpens(t *testing.T) {
	g := newRig(t)
	lock := forcejoin.Item{LockID: 1, ChatID: -1}
	if r := g.check(lock); r.Open() || len(r.Unknown) != 1 {
		t.Fatalf("unknown must not open: %+v", r)
	}
	g.m.v[-1] = membership.Out
	if r := g.check(lock); r.Open() || len(r.Missing) != 1 {
		t.Fatalf("%+v", r)
	}
	g.m.v[-1] = membership.In
	if !g.check(lock).Open() {
		t.Fatal("a member passes")
	}
}

func TestSponsorSlotAlonePassesWhenNobodyCanSay(t *testing.T) {
	g := newRig(t)
	slot := forcejoin.Item{ChatID: -2, PassIfUnverifiable: true, AcceptRequest: true}
	g.r.rows[[2]int64{-2, user}] = false
	r := g.check(slot)
	if !r.Open() || len(r.Offered) != 1 {
		t.Fatalf("%+v", r)
	}
	g.m.v[-2] = membership.Out
	if g.check(slot).Open() {
		t.Fatal("a sponsor slot is paid per real join: a request does not pass it")
	}
	if g.warns != 0 {
		t.Fatal("the owner is warned about their own locks only")
	}
}

func TestOptionalAndUncheckableAreOnlyOffered(t *testing.T) {
	g := newRig(t)
	g.m.v[-3] = membership.Out
	r := g.check(forcejoin.Item{ChatID: -3, Optional: true}, forcejoin.Item{ChatID: -4, Optional: true}, forcejoin.Item{Title: "link"})
	if !r.Open() || len(r.Offered) != 3 {
		t.Fatalf("%+v", r)
	}
}

func TestOnlyAYesIsRemembered(t *testing.T) {
	g := newRig(t)
	lock := forcejoin.Item{LockID: 1, ChatID: -1}
	g.m.v[-1] = membership.Out
	g.check(lock)
	g.m.v[-1] = membership.In
	if !g.check(lock).Open() {
		t.Fatal("«عضو شدم» asks again")
	}
	n := g.m.asked
	g.check(lock)
	if g.m.asked != n {
		t.Fatal("a yes is cached")
	}
	g.e.OnMember(context.Background(), -1, user, true, false, false)
	g.m.v[-1] = membership.Out
	if g.check(lock).Open() {
		t.Fatal("leaving forgets the cached yes")
	}
	g.m.v[-1] = membership.In
	g.check(lock)
	g.now = g.now.Add(2 * time.Minute)
	g.m.v[-1] = membership.Out
	if g.check(lock).Open() {
		t.Fatal("the cache expires")
	}
}

func TestJoinRequests(t *testing.T) {
	ctx := context.Background()
	g := newRig(t)
	g.m.v[-1] = membership.Out
	lock := forcejoin.Item{LockID: 1, ChatID: -1, AcceptRequest: true}
	locks := []forcejoin.Lock{{Kind: forcejoin.KindChat, ChatID: -1, JoinRequest: true}, {Kind: forcejoin.KindChat, ChatID: -5}}
	if err := g.e.OnJoinRequest(ctx, locks, -5, user, g.now); err != nil || len(g.r.rows) != 0 {
		t.Fatal("a chat without the switch keeps no request", err)
	}
	if err := g.e.OnJoinRequest(ctx, locks, -1, user, g.now); err != nil || !g.check(lock).Open() {
		t.Fatal("a pending request passes", err)
	}
	g.r.err = errors.New("down")
	if g.check(lock).Open() {
		t.Fatal("an unreadable request passes nothing")
	}
	g.r.err = nil
	g.r.rows[[2]int64{-1, user}] = true // they were inside and are out again
	if g.check(lock).Open() || len(g.r.rows) != 0 {
		t.Fatal("a used request does not pass twice", g.r.rows)
	}
}

func TestWarningsAreRateLimited(t *testing.T) {
	g := newRig(t)
	lock := forcejoin.Item{LockID: 1, ChatID: -1}
	g.check(lock)
	g.check(lock)
	g.e.Check(context.Background(), user, []forcejoin.Item{{LockID: 2, ChatID: -2}}, forcejoin.CheckOptions{})
	if g.warns != 1 {
		t.Fatal(g.warns)
	}
	g.now = g.now.Add(4 * time.Hour)
	g.check(lock)
	if g.warns != 2 {
		t.Fatal(g.warns)
	}
}

type chats struct{}

func (chats) GetChat(context.Context, string) (tg.Chat, error) {
	return tg.Chat{Title: "Found", Username: "found"}, nil
}

func TestWall(t *testing.T) {
	e, err := forcejoin.New(forcejoin.Config{Members: &members{}, Chats: chats{}})
	if err != nil {
		t.Fatal(err)
	}
	items := forcejoin.Items([]forcejoin.Lock{
		{ID: 1, Kind: forcejoin.KindChat, Active: true, ChatID: -1, Title: "A", URL: "https://t.me/a", JoinRequest: true, RequestURL: "https://t.me/+req"},
		{ID: 2, Kind: forcejoin.KindChat, Active: false, ChatID: -2},
		{ID: 3, Kind: forcejoin.KindChat, Active: true, ChatID: -3},
		{ID: 4, Kind: forcejoin.KindLink, Active: true, URL: "https://example.org"},
	})
	if len(items) != 3 || items[2].ChatID != 0 || !items[2].Optional {
		t.Fatalf("%+v", items)
	}
	w := forcejoin.Words{Prefix: "> ", Default: "Join", Joined: "Joined", Data: "ck:x", Style: "primary"}
	kb := e.Keyboard(context.Background(), forcejoin.Result{Missing: items[:2], Offered: items[2:]}, w).InlineKeyboard
	if len(kb) != 4 || kb[0][0].URL != "https://t.me/+req" || kb[1][0].URL != "https://t.me/found" || kb[1][0].Text != "> Found" ||
		kb[3][0].CallbackData != "ck:x" || kb[3][0].Style != "primary" {
		t.Fatalf("%+v", kb)
	}
}

type saysMembers map[int64]membership.Verdict

func (m saysMembers) Check(_ context.Context, chat, _ int64) membership.Result {
	return membership.Result{Verdict: m[chat]}
}

func TestOpenOnUnknownStopsOnlyADefiniteOutsider(t *testing.T) {
	items := []forcejoin.Item{{LockID: 1, ChatID: -1}, {LockID: 2, ChatID: -2}}
	strict, err := forcejoin.New(forcejoin.Config{Members: saysMembers{-1: membership.Unknown, -2: membership.In}})
	if err != nil {
		t.Fatal(err)
	}
	if strict.Check(context.Background(), 5, items, forcejoin.CheckOptions{}).Open() {
		t.Fatal("unknown opened without the option")
	}
	e, err := forcejoin.New(forcejoin.Config{Members: saysMembers{-1: membership.Unknown, -2: membership.In}, OpenOnUnknown: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := e.Check(context.Background(), 5, items, forcejoin.CheckOptions{}); !r.Open() {
		t.Fatalf("unknown closed: %+v", r)
	}
	out, err := forcejoin.New(forcejoin.Config{Members: saysMembers{-1: membership.Unknown, -2: membership.Out}, OpenOnUnknown: true})
	if err != nil {
		t.Fatal(err)
	}
	r := out.Check(context.Background(), 5, items, forcejoin.CheckOptions{})
	if r.Open() || len(r.Missing) != 1 || r.Missing[0].ChatID != -2 || len(r.Offered) != 1 {
		t.Fatalf("outsider: %+v", r)
	}
}
