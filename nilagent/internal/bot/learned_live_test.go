package bot

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// paced spaces the calls to a free model, tries a refused one again, and counts.
type paced struct {
	mu             sync.Mutex
	next           *llm.Client
	gap            time.Duration
	last           time.Time
	answers, teach int
	side           int // other side calls, such as learning about the person
	failed         int
}

func (p *paced) count(r llm.Request) {
	system := ""
	if len(r.Messages) > 0 {
		system = r.Messages[0].Content
	}
	switch {
	case strings.Contains(system, "[task:learn]"):
		p.teach++
	case strings.Contains(system, "[task:"):
		p.side++
	default:
		p.answers++
	}
}

func (p *paced) Complete(ctx context.Context, r llm.Request) (llm.Answer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count(r)
	var a llm.Answer
	var err error
	for try := range 3 {
		time.Sleep(time.Until(p.last.Add(p.gap)) + time.Duration(try)*20*time.Second)
		a, err = p.next.Complete(context.WithoutCancel(ctx), r)
		p.last = time.Now()
		if err == nil {
			return a, nil
		}
	}
	p.failed++
	return a, err
}

type talked struct{ Meaning, Kind, First, Again string }

// Sixty messages, then the same sixty worded otherwise by another person: the
// model calls of both rounds, and every answer from memory held against the
// meaning it was learned for.
//
//	NILAGENT_LIVE_LLM=... NILAGENT_LIVE_MODEL=... NILAGENT_LIVE_PAUSE=6s go test ./internal/bot -run TestLiveMemory -v -timeout 3h
func TestLiveMemory(t *testing.T) {
	url, name := os.Getenv("NILAGENT_LIVE_LLM"), os.Getenv("NILAGENT_LIVE_MODEL")
	if url == "" {
		t.Skip("set NILAGENT_LIVE_LLM and NILAGENT_LIVE_MODEL")
	}
	raw, err := os.ReadFile("testdata/talks.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []talked
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	// NILAGENT_LIVE_ONLY names the meanings to try, when quota is short.
	if only := strings.Fields(os.Getenv("NILAGENT_LIVE_ONLY")); len(only) > 0 {
		list = slices.DeleteFunc(list, func(c talked) bool { return !slices.Contains(only, c.Meaning) })
	}
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Features.LearnedAnswers, s.Model, s.Limits.MaxSteps, s.Access.Mode, s.Access.DailyLimit = true, name, 3, settings.ModeEveryone, 0
	})
	gap, _ := time.ParseDuration(os.Getenv("NILAGENT_LIVE_PAUSE"))
	model := &paced{next: llm.New(url, os.Getenv("NILAGENT_LIVE_KEY"), 2*time.Minute), gap: gap}
	w.bot.c.Model = model
	teachers := map[int64][]string{} // entry -> meanings that taught it
	round := func(who int64, again bool) (memory, wrong int) {
		for _, c := range list {
			text := c.First
			if again {
				text = c.Again
			}
			w.now.Add(90)              // no flood between test messages
			said := w.heard(who, text) //nolint:contextcheck // updates come as from Telegram
			entries, _, err := w.store.ListLearned(context.Background(), "", "", 200, 0)
			if err != nil {
				t.Fatal(err)
			}
			run := w.runs()
			fromMemory := len(run) > 0 && slices.Contains(run[0].Tools, "learned")
			for _, e := range entries {
				pool := slices.Concat(append([][]string{e.Data.Answers}, e.Data.Steps...)...)
				has := slices.ContainsFunc(pool, func(a string) bool { return strings.Contains(said, strings.ReplaceAll(a, "{n}", "")) })
				if !again && slices.Contains(e.Phrases, learned.Key(text, []string{"نیل", "nil"})) {
					teachers[e.ID] = append(teachers[e.ID], c.Meaning)
				}
				if fromMemory && has && again && !slices.Contains(teachers[e.ID], c.Meaning) {
					wrong++
					t.Logf("CHECK %q answered from %q (taught by %v)", text, e.Intent, teachers[e.ID])
				}
			}
			if fromMemory {
				memory++
			}
			t.Logf("%s %s memory=%v %q -> %q", c.Kind, c.Meaning, fromMemory, text, string([]rune(said)[:min(len([]rune(said)), 120)]))
		}
		return memory, wrong
	}
	m1, _ := round(owner, false)
	a1, t1 := model.answers, model.teach
	m2, wrong := round(guest, true)
	t.Logf("round 1: %d answer calls, %d learning calls, %d from memory", a1, t1, m1)
	t.Logf("round 2: %d answer calls, %d learning calls, %d from memory, %d to check as wrong matches; failed calls %d",
		model.answers-a1, model.teach-t1, m2, wrong, model.failed)
	entries, _, err := w.store.ListLearned(context.Background(), "", "", 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, e := range entries {
		for _, a := range slices.Concat(append([][]string{e.Data.Answers}, e.Data.Steps...)...) {
			if !learned.Screen(a) {
				t.Errorf("kept against the rules: %q", a)
			}
			all = append(all, e.Intent+": "+a)
		}
	}
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] }) //nolint:gosec // a sample to read
	t.Logf("other side calls: %d\n%d answers kept; a sample:\n%s", model.side, len(all), strings.Join(all[:min(len(all), 30)], "\n"))
}
