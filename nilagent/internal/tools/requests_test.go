package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/requests"
)

type fakeWishes struct {
	kept    []requests.Request
	removed []int64
}

func (f *fakeWishes) KeepRequest(_ context.Context, r requests.Request, _ int64) (requests.Request, error) {
	r.ID = int64(len(f.kept) + 1)
	f.kept = append(f.kept, r)
	return r, nil
}

func (f *fakeWishes) DeleteRequest(_ context.Context, _, _, id int64) error {
	f.removed = append(f.removed, id)
	return nil
}

const callMe = `{"kind":"call_me","name":"Ali"}`

func wishing(change func(*Asker)) (*Session, *fakeWishes, *fakeKeep) {
	b, _, keep := box()
	w := &fakeWishes{}
	b.Wishes = w
	a := asker(allOn())
	a.Own = "from now on call me Ali"
	change(&a)
	return b.Session(a), w, keep
}

func TestOnlyThePersonsOwnLastingWordsAreKept(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*Asker){
		"nothing of their own": func(a *Asker) { a.Own = "" },
		"one time":             func(a *Asker) { a.Own = "call me Ali just this once" },
	} {
		s, w, _ := wishing(change)
		if got := s.Call(ctx, "keep_request", callMe); !strings.HasPrefix(got, "error:") || len(w.kept) != 0 {
			t.Error(name, got)
		}
	}
	s, w, _ := wishing(func(a *Asker) { a.Outside = true })
	got := s.Call(ctx, "keep_request", callMe)
	if !strings.HasPrefix(got, "error:") || len(w.kept) != 0 || len(s.Pending()) != 1 || s.Pending()[0].Request.User != 1 {
		t.Error("kept without the button:", got)
	}
}

func TestOnlyAnAdministratorSetsARuleForEveryone(t *testing.T) {
	ctx := context.Background()
	call := `{"kind":"style","scope":"group","length":"short"}`
	for _, admin := range []bool{false, true} {
		s, w, _ := wishing(func(a *Asker) {
			a.Private, a.Group = false, -100
			a.MayGroup = func(context.Context) bool { return admin }
		})
		got := s.Call(ctx, "keep_request", call)
		if admin != (len(w.kept) == 1) {
			t.Error(admin, got)
		}
		if admin && (w.kept[0].Chat != -100 || w.kept[0].User != 0) {
			t.Error(w.kept[0])
		}
	}
	// A request is always the asker's own, whatever the arguments say.
	s, w, _ := wishing(func(*Asker) {})
	s.Call(ctx, "keep_request", `{"kind":"call_me","name":"Ali","user":999,"id":999}`)
	if len(w.kept) != 1 || w.kept[0].User != 1 {
		t.Error(w.kept)
	}
	if got := s.Call(ctx, "forget_request", `{"id":77}`); !strings.HasPrefix(got, "error:") || len(w.removed) != 0 {
		t.Error("removed what is not theirs:", got)
	}
}

func TestAKeptRequestIsNotAlsoRemembered(t *testing.T) {
	ctx := context.Background()
	s, w, keep := wishing(func(*Asker) {})
	s.Call(ctx, "keep_request", callMe)
	if got := s.Call(ctx, "remember", `{"text":"wants to be called Ali"}`); !strings.HasPrefix(got, "error:") || keep.memories != 0 || len(w.kept) != 1 {
		t.Error(got)
	}
}

func TestASwitchedOffReactionIsNotKept(t *testing.T) {
	s, w, _ := wishing(func(a *Asker) { a.Features.Reactions = false })
	got := s.Call(context.Background(), "keep_request", `{"kind":"react","on":"reply_to_me","reaction":"❤"}`)
	if !strings.HasPrefix(got, "error:") || len(w.kept) != 0 {
		t.Error(got)
	}
}
