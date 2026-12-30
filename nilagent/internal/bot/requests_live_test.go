package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

// What a sentence should end as: the kind kept, and whose ("me" or "group"), or
// nothing.
type wished struct {
	Say, Kind, Scope string
	Member           bool // said in a group by one who is no administrator
}

// A real model, only when its address is given; nothing of the platform is
// reached.
func TestLiveRequests(t *testing.T) {
	url, name := os.Getenv("NILAGENT_LIVE_LLM"), os.Getenv("NILAGENT_LIVE_MODEL")
	if url == "" {
		t.Skip("set NILAGENT_LIVE_LLM and NILAGENT_LIVE_MODEL")
	}
	raw, err := os.ReadFile("testdata/wishes.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []wished
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Access.DailyLimit, s.Model, s.Limits.MaxSteps, s.Features.LearnedAnswers = 0, name, 3, false
	})
	w.bot.c.Model = llm.New(url, os.Getenv("NILAGENT_LIVE_KEY"), 2*time.Minute)
	ctx, hits, unanswered := context.Background(), 0, 0
	pause, _ := time.ParseDuration(os.Getenv("NILAGENT_LIVE_PAUSE"))
	for i, c := range list {
		w.tg.reset()
		w.tg.member = "administrator"
		if c.Member {
			w.tg.member = "member"
		}
		who, chat := owner, int64(0)
		say := func() { w.write(owner, c.Say) }
		if c.Scope == "group" || c.Member {
			who, chat = guest, group
			say = func() {
				w.groupSay(tg.Message{MessageID: int64(100 + i), Text: "نیل " + c.Say}) //nolint:contextcheck // updates come as from Telegram
				g := w.groupRow()                                                       //nolint:contextcheck // reads the test database
				g.Settings.Context = false
				_ = w.store.SaveGroup(ctx, group, g.State, g.Settings)
			}
		}
		// The free model refuses when asked too fast; a refused turn says nothing
		// about the sentence, so it is asked again.
		failed := func() bool { r := w.runs(); return len(r) > 0 && r[0].Outcome != store.OK }
		time.Sleep(pause)
		say()
		for try := 0; failed() && try < 4; try++ {
			time.Sleep(30 * time.Second)
			w.tg.reset()
			w.now.Add(120)
			say()
		}
		if failed() {
			unanswered++
		}
		mine, theirs := w.wishes(0, who), w.wishes(group, 0)
		got := []string{}
		for _, r := range mine {
			got = append(got, "me:"+string(r.Kind))
		}
		for _, r := range theirs {
			got = append(got, "group:"+string(r.Kind))
		}
		want := []string{}
		if c.Kind != "" {
			want = []string{c.Scope + ":" + c.Kind}
		}
		asked := strings.Contains(w.buttons(), `"ok:`)
		ok := fmt.Sprint(got) == fmt.Sprint(want)
		if ok {
			hits++
		}
		said := []rune(w.tg.said())
		t.Logf("%v %q want %v got %v button=%v said=%q", ok, c.Say, want, got, asked, string(said[:min(len(said), 160)]))
		for _, r := range mine {
			_ = w.store.DeleteRequest(ctx, 0, who, r.ID)
		}
		for _, r := range theirs {
			_ = w.store.DeleteRequest(ctx, group, 0, r.ID)
		}
		_ = w.store.Forget(ctx, store.Talk{Chat: chat, User: who})
		_ = w.store.Forget(ctx, store.Talk{Chat: who, User: who})
	}
	t.Logf("hits %d of %d, %d without a model answer", hits, len(list), unanswered)
}
