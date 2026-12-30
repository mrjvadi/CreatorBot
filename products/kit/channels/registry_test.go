package channels_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/channels"
	"github.com/mrjvadi/products/kit/pgstore"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu     sync.Mutex
	admins map[int64]bool
	rows   map[int64]channels.Channel
}

func (f *fakeStore) IsAdmin(_ context.Context, id int64) (bool, error) { return f.admins[id], nil }
func (f *fakeStore) Owners(context.Context) ([]int64, error)           { return []int64{1}, nil }
func (f *fakeStore) Channel(_ context.Context, id int64) (channels.Channel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.rows[id]
	if !ok {
		return c, pgstore.ErrNotFound
	}
	return c, nil
}
func (f *fakeStore) Channels(context.Context) ([]channels.Channel, error) { return nil, nil }
func (f *fakeStore) Observe(_ context.Context, o channels.Observation) (channels.Outcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev, had := f.rows[o.ChatID]
	state := channels.StateLost
	if o.OK {
		state = channels.StateOK
	}
	c := channels.Channel{ChatID: o.ChatID, Title: o.Title, State: state, Reason: o.Reason, Rights: o.Rights, AddedBy: o.By}
	if had {
		c.AddedBy = prev.AddedBy
	}
	f.rows[o.ChatID] = c
	return channels.Outcome{Channel: c, Created: !had, WentLost: had && prev.OK() && !o.OK, Recovered: had && !prev.OK() && o.OK}, nil
}

type fakeTG struct{ left []int64 }

func (f *fakeTG) GetChatMember(context.Context, int64, int64) (tg.ChatMember, error) {
	return tg.ChatMember{}, nil
}
func (f *fakeTG) GetChat(context.Context, string) (tg.Chat, error) { return tg.Chat{}, errors.New("x") }
func (f *fakeTG) LeaveChat(_ context.Context, c int64) error       { f.left = append(f.left, c); return nil }

type notes struct{ got []string }

func (n *notes) Notify(_ context.Context, _ int64, text string) { n.got = append(n.got, text) }

type words struct{}

func (words) Registered(string) string        { return "added" }
func (words) RegisteredNoRight(string) string { return "added-no-right" }
func (words) Lost(_, reason string) string    { return "lost:" + reason }
func (words) Recovered(string) string         { return "back" }

func rig(need channels.Need) (*channels.Registry, *fakeStore, *notes) {
	st := &fakeStore{admins: map[int64]bool{2: true}, rows: map[int64]channels.Channel{}}
	n := &notes{}
	r := channels.New(&fakeTG{}, st, n, words{}, channels.Options{Need: need}, 9, func() time.Time { return t0 },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r, st, n
}

func promoted(post, edit, del bool) tg.ChatMemberUpdated {
	return tg.ChatMemberUpdated{Chat: tg.Chat{ID: -100, Type: "channel", Title: "News"}, From: tg.User{ID: 2},
		NewChatMember: tg.ChatMember{Status: "administrator", CanPostMessages: post, CanEditMessages: edit, CanDeleteMessages: del}}
}

func TestTheNeededRightsDecideWhetherAChannelIsServed(t *testing.T) {
	need := channels.NeedPost | channels.NeedEdit | channels.NeedDelete
	for name, c := range map[string]struct {
		post, edit, del bool
		reason          string
	}{
		"all three":    {true, true, true, ""},
		"cannot post":  {false, true, true, channels.ReasonNoPostRight},
		"cannot edit":  {true, false, true, channels.ReasonNoEditRight},
		"cannot erase": {true, true, false, channels.ReasonNoDeleteRight},
	} {
		t.Run(name, func(t *testing.T) {
			r, st, _ := rig(need)
			r.OnMyChatMember(context.Background(), promoted(c.post, c.edit, c.del))
			got := st.rows[-100]
			if got.OK() != (c.reason == "") || got.Reason != c.reason {
				t.Fatal(got)
			}
		})
	}
}

func TestALossIsToldOnceAndALossOfAnyNeededRightCounts(t *testing.T) {
	r, st, n := rig(channels.NeedPost | channels.NeedDelete)
	ctx := context.Background()
	r.OnMyChatMember(ctx, promoted(true, false, true))
	r.OnMyChatMember(ctx, promoted(true, false, false))
	r.OnMyChatMember(ctx, promoted(true, false, false))
	if st.rows[-100].Reason != channels.ReasonNoDeleteRight {
		t.Fatal(st.rows[-100])
	}
	lost := 0
	for _, s := range n.got {
		if s == "lost:no_delete_right" {
			lost++
		}
	}
	if lost != 2 { // the person who added it and the owner, once each
		t.Fatal(n.got)
	}
}

func TestAStrangersChannelIsLeftNotRecorded(t *testing.T) {
	r, st, _ := rig(channels.NeedPost)
	u := promoted(true, true, true)
	u.From.ID = 77
	r.OnMyChatMember(context.Background(), u)
	if len(st.rows) != 0 {
		t.Fatal("recorded a stranger's channel")
	}
}
