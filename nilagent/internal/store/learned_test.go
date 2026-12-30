package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
)

func TestWhatIsLearnedIsFoundBoundedAndPruned(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	talk := learned.Entry{Class: learned.Talk, Intent: "greeting", Created: now, Data: learned.Data{Answers: []string{"a", "b", "c"}}}
	first, err := s.Keep(ctx, talk, []string{"سلام چطوری رفیق"})
	if err != nil {
		t.Fatal(err)
	}
	// A new wording of a known meaning is only added to it.
	talk.Data.Answers = []string{"other"}
	again, err := s.Keep(ctx, talk, []string{"درود بر تو"})
	if err != nil || again.ID != first.ID {
		t.Fatalf("a second row: %v %v", again.ID, err)
	}
	for _, near := range []string{"سلام چطوری رفیقم", "سلام چطوری رفیق"} {
		if e, _, ok, err := s.Near(ctx, near, []string{""}); err != nil || !ok || e.ID != first.ID {
			t.Errorf("near %q: %v %v", near, ok, err)
		}
	}
	for _, far := range []string{"سلام چطوری دشمن", "قیمت دلار چنده", "سلام نیستی رفیق"} {
		if _, _, ok, err := s.Near(ctx, far, []string{""}); err != nil || ok {
			t.Errorf("%q was taken for a greeting: %v", far, err)
		}
	}
	for i, want := range []bool{true, true, false} {
		if ok, err := s.SpendLesson(ctx, "2026-12-25", 2); err != nil || ok != want {
			t.Errorf("lesson %d: %v %v", i, ok, err)
		}
	}
	if err := s.PruneLearned(ctx, now.Add(learned.Unused+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, total, err := s.ListLearned(ctx, "", "", 10, 0); err != nil || total != 0 {
		t.Errorf("unused entries stayed: %d %v", total, err)
	}
}
