package store

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/testdb"
)

const (
	ann int64 = 5_000_000_001
	bob int64 = 5_000_000_002
)

func open(t *testing.T) *Store {
	s, err := Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestOnePersonNeverSeesOrChangesAnothers(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	id, err := s.Remember(ctx, ann, "ann's secret", now)
	if err != nil {
		t.Fatal(err)
	}
	rid, err := s.AddReminder(ctx, Reminder{User: ann, Chat: ann, Content: "x", Due: now.Add(time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddExchange(ctx, Talk{ann, ann}, "q", "a", nil, now); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Memories(ctx, bob); len(m) != 0 {
		t.Error("bob reads ann's memory", m)
	}
	if r, _ := s.Reminders(ctx, bob); len(r) != 0 {
		t.Error("bob reads ann's reminder", r)
	}
	if _, turns, _ := s.History(ctx, Talk{ann, bob}); len(turns) != 0 {
		t.Error("bob reads ann's talk")
	}
	if err := s.ForgetMemory(ctx, bob, id); !errors.Is(err, ErrNotFound) {
		t.Error("bob forgets ann's memory", err)
	}
	if err := s.CancelReminder(ctx, bob, rid); !errors.Is(err, ErrNotFound) {
		t.Error("bob cancels ann's reminder", err)
	}
	if err := s.ForgetMemory(ctx, bob, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(ctx, bob); err != nil {
		t.Fatal(err)
	}
	m, _ := s.Memories(ctx, ann)
	r, _ := s.Reminders(ctx, ann)
	_, turns, _ := s.History(ctx, Talk{ann, ann})
	if len(m) != 1 || len(r) != 1 || len(turns) != 2 {
		t.Fatal("ann lost something:", m, r, turns)
	}
	if err := s.Erase(ctx, ann); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Memories(ctx, ann)
	_, turns, _ = s.History(ctx, Talk{ann, ann})
	if len(m) != 0 || len(turns) != 0 {
		t.Error("erase left", m, turns)
	}
}

func TestTheDailyLimitAndTheMemoryCapHoldUnderConcurrency(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	if _, err := s.Seen(ctx, ann, "Ann", "", now); err != nil {
		t.Fatal(err)
	}
	var spent, kept atomic.Int32
	var wg sync.WaitGroup
	for range MaxMemories + 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if ok, err := s.Spend(ctx, ann, "2026-12-25", 5); err == nil && ok {
				spent.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := s.Remember(ctx, ann, "m", now); err == nil {
				kept.Add(1)
			}
		}()
	}
	wg.Wait()
	if spent.Load() != 5 || kept.Load() != MaxMemories {
		t.Errorf("spent=%d kept=%d", spent.Load(), kept.Load())
	}
	if ok, _ := s.Spend(ctx, ann, "2026-12-26", 5); !ok {
		t.Error("a new day starts again")
	}
	if ok, _ := s.Spend(ctx, ann, "2026-12-26", 0); !ok {
		t.Error("0 means no limit")
	}
}

func TestADueReminderIsClaimedByOneCallerOnly(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	for range 10 {
		if _, err := s.AddReminder(ctx, Reminder{User: ann, Chat: ann, Content: "x", Due: now.Add(-time.Minute)}, now); err != nil {
			t.Fatal(err)
		}
	}
	var got atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			due, err := s.ClaimDue(ctx, now, 10)
			if err != nil {
				t.Error(err)
			}
			got.Add(int32(len(due)))
		}()
	}
	wg.Wait()
	if got.Load() != 10 {
		t.Errorf("claimed %d times", got.Load())
	}
}

func TestSettingsChangeOnlyFromTheVersionRead(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	base := settings.Default("aiFree")
	v, err := s.Settings(ctx, base)
	if err != nil || v.Version != 0 {
		t.Fatal(v, err)
	}
	v.Persona.Name = "Nila"
	saved, err := s.SaveSettings(ctx, v, now)
	if err != nil || saved.Version != 1 {
		t.Fatal(saved, err)
	}
	if _, err := s.SaveSettings(ctx, v, now); !errors.Is(err, ErrVersion) {
		t.Error("a second first save:", err)
	}
	if _, err := s.SaveSettings(ctx, saved, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(ctx, saved, now); !errors.Is(err, ErrVersion) {
		t.Error("stale:", err)
	}
	if got, _ := s.Settings(ctx, base); got.Version != 2 || got.Persona.Name != "Nila" {
		t.Error(got)
	}
}

func TestOldTalkIsPrunedAndAnUpdateIsSeenOnce(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	if err := s.AddExchange(ctx, Talk{ann, ann}, "q", "a", []string{"https://x.test"}, now.AddDate(0, 0, -31)); err != nil {
		t.Fatal(err)
	}
	if err := s.Fold(ctx, Talk{ann, ann}, "old words", 0, now.AddDate(0, 0, -31)); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, 30, now); err != nil {
		t.Fatal(err)
	}
	sum, turns, err := s.History(ctx, Talk{ann, ann})
	if err != nil || sum != "" || len(turns) != 0 {
		t.Error(sum, turns, err)
	}
	a, _ := s.FirstSight(ctx, 7, now)
	b, _ := s.FirstSight(ctx, 7, now)
	if !a || b {
		t.Error(a, b)
	}
}

func TestAProfileKeepsOneOfASingleKindAndAtMostFortyFacts(t *testing.T) {
	st, err := Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, now := context.Background(), time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	for _, city := range []string{"Tabriz", "Shiraz"} {
		if err := st.Learn(ctx, 1, profile.Fact{Kind: profile.City, Value: city}, now); err != nil {
			t.Fatal(err)
		}
	}
	f, err := st.Facts(ctx, 1, now)
	if err != nil || len(f) != 1 || f[0].Value != "Shiraz" {
		t.Fatal(f, err)
	}
	for i := range profile.MaxFacts + 5 {
		if err := st.Learn(ctx, 1, profile.Fact{Kind: profile.Tech, Value: "t" + strconv.Itoa(i)}, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if f, err = st.Facts(ctx, 1, now.Add(time.Hour)); err != nil || len(f) != profile.MaxFacts {
		t.Fatal(len(f), err)
	}
	// Unused for long enough, a topic drops out.
	if f, err = st.Facts(ctx, 1, now.Add(3*profile.HalfLife)); err != nil || len(f) != 1 || f[0].Kind != profile.City {
		t.Error("weak topics stay:", len(f), err)
	}
}

func TestPersianQuestionsAreFoundByTheirLikeness(t *testing.T) {
	st, err := Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, now := context.Background(), time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	q := bank.Key("پایتخت استان گلستان کجاست")
	if _, err := st.SaveEntry(ctx, bank.Entry{Kind: "place", Question: q, Key: q, Answer: "a", Lang: "fa", LearnedAt: now, CheckedAt: now, ExpiresAt: now}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Similar(ctx, bank.Key("پایتخت استان گلستان کدام شهر است؟"), "fa")
	if err != nil || len(got) != 1 {
		t.Fatal("not found:", got, err)
	}
	if got, err = st.Similar(ctx, bank.Key("بهترین غذای تابستانی"), "fa"); err != nil || len(got) != 0 {
		t.Error("an unrelated question matched:", got, err)
	}
}
