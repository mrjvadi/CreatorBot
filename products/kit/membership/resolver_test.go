package membership

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)} }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type fakePeer struct {
	covers bool
	res    linkv1.CheckResult
	err    error
	calls  int
}

func (f *fakePeer) Check(context.Context, int64, int64) (linkv1.CheckResult, error) {
	f.calls++
	return f.res, f.err
}
func (f *fakePeer) Covers(context.Context, int64) bool { return f.covers }

type fakeOwn struct {
	cm    tg.ChatMember
	err   error
	calls int
}

func (f *fakeOwn) GetChatMember(context.Context, int64, int64) (tg.ChatMember, error) {
	f.calls++
	return f.cm, f.err
}

func ptr[T any](v T) *T { return &v }

const chat, user = int64(-1001), int64(7)

func member(state linkv1.State, pass bool) linkv1.CheckResult {
	return linkv1.CheckResult{State: state, Pass: pass, CheckedAt: 1_700_000_000_000}
}

func TestTheResolverFollowsTheOrderOfTheSpec(t *testing.T) {
	boom := errors.New("timeout")
	cases := []struct {
		name     string
		peer     *fakePeer
		own      *fakeOwn
		want     Verdict
		source   string
		peerCall int
		ownCall  int
	}{
		{"a covering peer says member", &fakePeer{covers: true, res: member(linkv1.StateMember, true)}, &fakeOwn{}, In, "member", 1, 0},
		{"a covering peer says absent", &fakePeer{covers: true, res: member(linkv1.StateAbsent, false)}, &fakeOwn{}, Out, "member", 1, 0},
		{"a request the channel accepts passes", &fakePeer{covers: true, res: member(linkv1.StateRequested, true)}, &fakeOwn{}, In, "member", 1, 0},
		{"a request the channel does not accept does not pass", &fakePeer{covers: true, res: member(linkv1.StateRequested, false)}, &fakeOwn{}, Out, "member", 1, 0},
		{"a peer that does not cover the chat is not asked", &fakePeer{covers: false}, &fakeOwn{cm: tg.ChatMember{Status: "member"}}, In, "bot", 0, 1},
		{"unknown from the peer falls back to the bot", &fakePeer{covers: true, res: member(linkv1.StateUnknown, false)}, &fakeOwn{cm: tg.ChatMember{Status: "left"}}, Out, "bot", 1, 1},
		{"a peer error falls back to the bot", &fakePeer{covers: true, err: boom}, &fakeOwn{cm: tg.ChatMember{Status: "administrator"}}, In, "bot", 1, 1},
		{"an impossible answer falls back to the bot", &fakePeer{covers: true, res: linkv1.CheckResult{State: linkv1.StateAbsent, Pass: true}}, &fakeOwn{cm: tg.ChatMember{Status: "kicked"}}, Out, "bot", 1, 1},
		{"both failing is unknown", &fakePeer{covers: true, err: boom}, &fakeOwn{err: boom}, Unknown, "", 1, 1},
		{"no peer covering and the bot failing is unknown", &fakePeer{}, &fakeOwn{err: boom}, Unknown, "", 0, 1},
		{"a status nobody knows is unknown", &fakePeer{}, &fakeOwn{cm: tg.ChatMember{Status: "who"}}, Unknown, "", 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := NewResolver([]Peer{c.peer}, c.own, newClock().now, quiet())
			got := r.Check(t.Context(), chat, user)
			if got.Verdict != c.want || got.Source != c.source || c.peer.calls != c.peerCall || c.own.calls != c.ownCall {
				t.Fatalf("got %+v peer calls %d own calls %d", got, c.peer.calls, c.own.calls)
			}
		})
	}
}

func TestAnUnknownAnswerNeverLetsAnyoneIn(t *testing.T) {
	r := NewResolver([]Peer{&fakePeer{covers: true, err: errors.New("x")}}, &fakeOwn{err: errors.New("x")}, newClock().now, quiet())
	if got := r.Check(t.Context(), chat, user); got.Verdict == In || got.Verdict != Unknown {
		t.Fatalf("%+v", got)
	}
	if (Result{}).Verdict != Unknown {
		t.Fatal("the zero Result must be Unknown")
	}
	none := NewResolver(nil, nil, newClock().now, quiet())
	if got := none.Check(t.Context(), chat, user); got.Verdict != Unknown {
		t.Fatalf("with nobody to ask: %+v", got)
	}
}

func TestARestrictedUserIsInOnlyWithIsMember(t *testing.T) {
	cases := []struct {
		name string
		cm   tg.ChatMember
		want Verdict
	}{
		{"restricted and still a member", tg.ChatMember{Status: "restricted", IsMember: ptr(true)}, In},
		{"restricted without the flag", tg.ChatMember{Status: "restricted"}, In},
		{"restricted and gone", tg.ChatMember{Status: "restricted", IsMember: ptr(false)}, Out},
		{"creator", tg.ChatMember{Status: "creator"}, In},
		{"kicked", tg.ChatMember{Status: "kicked"}, Out},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := NewResolver(nil, &fakeOwn{cm: c.cm}, newClock().now, quiet())
			if got := r.Check(t.Context(), chat, user).Verdict; got != c.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestAMalformedQuestionIsUnknownWithoutAskingAnyone(t *testing.T) {
	p, o := &fakePeer{covers: true, res: member(linkv1.StateMember, true)}, &fakeOwn{cm: tg.ChatMember{Status: "member"}}
	r := NewResolver([]Peer{p}, o, newClock().now, quiet())
	for _, q := range [][2]int64{{5, user}, {chat, 0}, {chat, -3}} {
		if got := r.Check(t.Context(), q[0], q[1]); got.Verdict != Unknown {
			t.Fatalf("%v: %+v", q, got)
		}
	}
	if p.calls+o.calls != 0 {
		t.Fatal("a question that cannot be right was sent on")
	}
}

func TestThePeerIsSkippedFor30SecondsAfterThreeFailuresInARow(t *testing.T) {
	clk := newClock()
	p := &fakePeer{covers: true, err: errors.New("timeout")}
	o := &fakeOwn{cm: tg.ChatMember{Status: "member"}}
	r := NewResolver([]Peer{p}, o, clk.now, quiet())
	for i := 0; i < 3; i++ {
		r.Check(t.Context(), chat, user)
	}
	if p.calls != 3 {
		t.Fatalf("calls %d", p.calls)
	}
	r.Check(t.Context(), chat, user)
	clk.advance(29 * time.Second)
	r.Check(t.Context(), chat, user)
	if p.calls != 3 {
		t.Fatalf("the open breaker still let %d calls through", p.calls)
	}
	if o.calls != 5 {
		t.Fatalf("the bot must answer meanwhile, own calls %d", o.calls)
	}
	clk.advance(2 * time.Second)
	r.Check(t.Context(), chat, user)
	if p.calls != 4 {
		t.Fatalf("after 30 s the peer must be tried again, calls %d", p.calls)
	}
	r.Check(t.Context(), chat, user)
	if p.calls != 4 {
		t.Fatalf("one failure after the pause must open it again at once, calls %d", p.calls)
	}
}

func TestASuccessResetsTheFailureCount(t *testing.T) {
	p := &fakePeer{covers: true, err: errors.New("timeout")}
	r := NewResolver([]Peer{p}, nil, newClock().now, quiet())
	r.Check(t.Context(), chat, user)
	r.Check(t.Context(), chat, user)
	p.err, p.res = nil, member(linkv1.StateMember, true)
	r.Check(t.Context(), chat, user)
	p.err = errors.New("timeout")
	r.Check(t.Context(), chat, user)
	r.Check(t.Context(), chat, user)
	before := p.calls
	r.Check(t.Context(), chat, user)
	if p.calls != before+1 {
		t.Fatalf("two failures after a success must not open the breaker (calls %d -> %d)", before, p.calls)
	}
}

func TestAnUnknownAnswerFromAHealthyPeerDoesNotOpenTheBreaker(t *testing.T) {
	p := &fakePeer{covers: true, res: member(linkv1.StateUnknown, false)}
	r := NewResolver([]Peer{p}, nil, newClock().now, quiet())
	for i := 0; i < 5; i++ {
		r.Check(t.Context(), chat, user)
	}
	if p.calls != 5 {
		t.Fatalf("calls %d", p.calls)
	}
}

func TestVerifiableSaysWhoCanCheckAChat(t *testing.T) {
	cases := []struct {
		name    string
		peer    *fakePeer
		own     *fakeOwn
		self    int64
		wantOK  bool
		wantHow string
	}{
		{"the member bot has it", &fakePeer{covers: true}, &fakeOwn{}, 99, true, "member"},
		{"the bot is admin itself", &fakePeer{}, &fakeOwn{cm: tg.ChatMember{Status: "administrator"}}, 99, true, "bot"},
		{"the bot is only a member", &fakePeer{}, &fakeOwn{cm: tg.ChatMember{Status: "member"}}, 99, false, "not_admin"},
		{"telegram cannot be asked", &fakePeer{}, &fakeOwn{err: errors.New("x")}, 99, false, "unavailable"},
		{"the bot's id is unknown", &fakePeer{}, &fakeOwn{cm: tg.ChatMember{Status: "administrator"}}, 0, false, "no_bot"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := NewResolver([]Peer{c.peer}, c.own, newClock().now, quiet(), WithSelfID(c.self))
			ok, how := r.Verifiable(t.Context(), chat)
			if ok != c.wantOK || how != c.wantHow {
				t.Fatalf("got %v %q", ok, how)
			}
		})
	}
}
