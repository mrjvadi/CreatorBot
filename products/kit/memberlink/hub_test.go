package memberlink_test

import (
	"context"
	"errors"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/memberlink"
	"github.com/mrjvadi/products/kit/memberlink/memberlinktest"
	"github.com/mrjvadi/products/kit/membership"
)

const (
	chat  = int64(-1001)
	user  = int64(42)
	botID = int64(7)
)

// ownTG is the bot's own Telegram view: a status per (chat, user), or an error.
type ownTG struct {
	status map[[2]int64]tg.ChatMember
	err    error
}

func (o *ownTG) GetChatMember(_ context.Context, c, u int64) (tg.ChatMember, error) {
	if o.err != nil {
		return tg.ChatMember{}, o.err
	}
	if m, ok := o.status[[2]int64{c, u}]; ok {
		return m, nil
	}
	return tg.ChatMember{Status: "left"}, nil
}

func newOwn() *ownTG { return &ownTG{status: map[[2]int64]tg.ChatMember{}} }

// hubFor makes a hub over a paired fake ممبر that covers chat.
func hubFor(t *testing.T, own *ownTG) (*memberlink.Hub, *memberlinktest.World) {
	t.Helper()
	w := memberlinktest.NewWorld(t, memberlinktest.NATS(t), "uploader")
	w.Member.SetChannels(linkv1.Channel{ChatID: chat, Title: "News", OK: true})
	h := memberlink.New(memberlink.Config{Pairs: w.Consumer, Caller: w.Client, Own: own, SelfID: botID, Log: memberlinktest.Quiet()})
	if err := h.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := h.Channels(t.Context()); len(got.Channels) != 1 { // also loads the coverage
		t.Fatalf("coverage not loaded: %+v", got)
	}
	return h, w
}

func TestAMemberAnswerIsUsed(t *testing.T) {
	own := newOwn()
	h, w := hubFor(t, own)
	w.Member.Answer(chat, user, linkv1.StateMember, true)
	res := h.Check(t.Context(), chat, user)
	if res.Verdict != membership.In || res.Source != "member" {
		t.Fatalf("got %+v", res)
	}
	w.Member.Answer(chat, user, linkv1.StateAbsent, false)
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.Out || res.Source != "member" {
		t.Fatalf("got %+v", res)
	}
}

func TestARequestCountsOnlyWhenTheMemberSaysPass(t *testing.T) {
	h, w := hubFor(t, newOwn())
	w.Member.Answer(chat, user, linkv1.StateRequested, true)
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.In || !res.Requested {
		t.Fatalf("an accepted request: %+v", res)
	}
	w.Member.Answer(chat, user, linkv1.StateRequested, false)
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.Out {
		t.Fatalf("a request the channel does not accept: %+v", res)
	}
}

func TestADeadMemberFallsBackToTheBotsOwnCheck(t *testing.T) {
	own := newOwn()
	own.status[[2]int64{chat, user}] = tg.ChatMember{Status: "member"}
	h, w := hubFor(t, own)
	w.Member.Stop()
	res := h.Check(t.Context(), chat, user)
	if res.Verdict != membership.In || res.Source != "bot" {
		t.Fatalf("got %+v", res)
	}
}

func TestWhenNobodyCanAnswerTheUserDoesNotPass(t *testing.T) {
	own := newOwn()
	own.err = errors.New("telegram down")
	h, w := hubFor(t, own)
	w.Member.Stop()
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.Unknown {
		t.Fatalf("got %+v", res)
	}
}

func TestARestrictedUserWhoLeftIsOut(t *testing.T) {
	gone := false
	own := newOwn()
	own.status[[2]int64{chat, user}] = tg.ChatMember{Status: "restricted", IsMember: &gone}
	h := memberlink.New(memberlink.Config{Own: own, SelfID: botID, Log: memberlinktest.Quiet()})
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.Out {
		t.Fatalf("got %+v", res)
	}
}

func TestWithoutABusTheBotsOwnViewDecidesAlone(t *testing.T) {
	own := newOwn()
	own.status[[2]int64{chat, user}] = tg.ChatMember{Status: "administrator"}
	h := memberlink.New(memberlink.Config{Own: own, SelfID: botID, Log: memberlinktest.Quiet()})
	if h.Enabled() {
		t.Fatal("no bus, no member")
	}
	if err := h.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res := h.Check(t.Context(), chat, user); res.Verdict != membership.In || res.Source != "bot" {
		t.Fatalf("got %+v", res)
	}
	if l := h.Channels(t.Context()); l.Enabled || len(l.Channels) != 0 {
		t.Fatalf("got %+v", l)
	}
}

func TestACoveredChatCanBeLockedAndAnUncoveredOneNeedsTheBotAsAdmin(t *testing.T) {
	own := newOwn()
	h, _ := hubFor(t, own)
	if ok, how := h.Verifiable(t.Context(), chat); !ok || how != "member" {
		t.Fatalf("covered: %v %s", ok, how)
	}
	other := int64(-2002)
	if ok, how := h.Verifiable(t.Context(), other); ok || how != "not_admin" {
		t.Fatalf("nobody can check it: %v %s", ok, how)
	}
	own.status[[2]int64{other, botID}] = tg.ChatMember{Status: "administrator"}
	if ok, how := h.Verifiable(t.Context(), other); !ok || how != "bot" {
		t.Fatalf("bot is admin: %v %s", ok, how)
	}
}

func TestDisconnectingTheMemberDropsItAtOnce(t *testing.T) {
	h, w := hubFor(t, newOwn())
	store := h.Watch(w.Consumer)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	if err := store.Delete(t.Context(), w.Member.Self.Address); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok, _ := h.Verifiable(t.Context(), chat); !ok {
			return
		}
	}
	t.Fatal("the member was still used after it was disconnected")
}

func TestOnlyConnectedMembersAreUsed(t *testing.T) {
	store := memberlinktest.NewMemStore()
	in := link.Issued{KeyID: 1}
	if _, err := store.Put(t.Context(), link.NewPair{Address: link.AddressOf("x"), Product: "uploader"}, in); err != nil {
		t.Fatal(err)
	}
	w := memberlinktest.NewWorld(t, memberlinktest.NATS(t), "uploader")
	h := memberlink.New(memberlink.Config{Pairs: store, Caller: w.Client, SelfID: botID, Log: memberlinktest.Quiet()})
	if err := h.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := h.Channels(t.Context()); len(l.Channels) != 0 || len(l.Unreachable) != 0 {
		t.Fatalf("a pairing with another kind of bot is not a member: %+v", l)
	}
}
