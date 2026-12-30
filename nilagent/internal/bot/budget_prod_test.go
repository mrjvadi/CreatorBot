package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// outputEach is what a step's answer, its reasoning included, is taken to cost
// at the effort and cap the client asks for.
const outputEach = 300

const line = "دولت امروز دربارهٔ طرح تازهٔ حمل و نقل شهری و بودجهٔ آن توضیح داد و گفت اجرای آن از ماه آینده آغاز می‌شود. "

// longPage is a page as long as real ones: what is asked about is in its middle.
func longPage() string {
	var b strings.Builder
	b.WriteString("<title>گزارش طرح مترو</title>")
	for i := range 40 {
		if i == 20 {
			b.WriteString("<p>خط تازهٔ مترو شیراز در 2027 با 12 ایستگاه باز می‌شود.</p>")
		}
		fmt.Fprintf(&b, "<p>بند %d: %s</p>", i, strings.Repeat(line, 2))
	}
	return b.String()
}

type fiveResults struct{ base string }

func (f fiveResults) Search(context.Context, string, bool, int) ([]search.Result, error) {
	var out []search.Result
	for i := range 5 {
		out = append(out, search.Result{Title: fmt.Sprintf("خبر %d دربارهٔ خط تازهٔ مترو شیراز و زمان‌بندی آن", i),
			URL: fmt.Sprintf("%s/long%d", f.base, i), Snippet: strings.Repeat(line, 3)})
	}
	return out, nil
}

// inAll is what a run takes in all: every request sent, and an answer for each.
func inAll(bodies []string) int {
	n := 0
	for _, b := range bodies {
		n += tokens(b) + outputEach
	}
	return n
}

// lived is a world as after weeks of use: a long talk, what is known about the
// person, standing requests and a busy group.
func lived(t *testing.T) *world {
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Access.Mode, s.Access.DailyLimit = settings.ModeEveryone, 0
		s.Features.LearnProfile = true
	})
	w.bot.c.Tools.Search = fiveResults{w.web.URL}
	ctx := context.Background()
	for i := range 12 {
		if _, err := w.store.Remember(ctx, owner, fmt.Sprintf("یادت باشه مورد %d: %s", i, line), w.bot.c.Now()); err != nil {
			t.Fatal(err)
		}
		if err := w.store.Learn(ctx, owner, profile.Fact{Kind: "interest", Value: fmt.Sprintf("مترو و قطار %d", i)}, w.bot.c.Now()); err != nil {
			t.Fatal(err)
		}
		w.model.script(reply{text: strings.Repeat(line, 8)})
		w.write(owner, fmt.Sprintf("سؤال %d: %s", i, line))
		w.now.Add(90)
	}
	for i := range 20 {
		w.groupSay(tg.Message{MessageID: int64(100 + i), Text: strings.Repeat(line, 4)})
	}
	w.model.metered = true
	return w
}

// The estimated tokens of a whole question with inputs like those of a busy
// bot: a searched one stays under 8000, a plain one under 2000.
func TestAQuestionStaysWithinItsBudgetWithRealInputs(t *testing.T) {
	w := lived(t)
	open := func(n string) reply { return reply{tool: "open_page", args: `{"url":"` + n + `"}`} }
	search := []reply{{tool: "web_search", args: `{"query":"مترو شیراز"}`}, open("1"), open("2"), open("3"), {text: "خط تازه 2027 باز می‌شود."}}
	for _, c := range []struct {
		kind    string
		group   bool
		text    string
		replies []reply
		budget  int
	}{
		{"plain private", false, "فتوسنتز چیه؟", nil, 2000},
		{"plain group", true, "نیل فتوسنتز چیه؟", nil, 2000},
		{"searched private", false, "دربارهٔ خط تازهٔ مترو شیراز در وب بگرد", search, 8000},
		{"searched group", true, "نیل دربارهٔ خط تازهٔ مترو شیراز در وب بگرد", search, 8000},
	} {
		w.now.Add(90)
		w.model.script(c.replies...)
		if c.group {
			w.groupSay(tg.Message{MessageID: 500, Text: c.text})
		} else {
			w.write(owner, c.text)
		}
		bodies := w.model.asked()
		var sizes []string
		for _, b := range bodies {
			s := weigh(t, b)
			sizes = append(sizes, fmt.Sprintf("{all %d, system %d, tools %d, history %d, results %d, question %d}", s.total, s.system, s.tools,
				s.history, s.results, s.total-s.system-s.tools-s.history-s.results))
		}
		t.Logf("BUDGET %s: %d steps, %d in all: %s", c.kind, len(bodies), inAll(bodies), strings.Join(sizes, " "))
		if len(bodies) == 0 || inAll(bodies) > c.budget {
			t.Errorf("%s: %d in all, over %d", c.kind, inAll(bodies), c.budget)
		}
		if c.replies != nil && len(bodies) > 0 && !strings.Contains(bodies[len(bodies)-1], "2027") {
			t.Errorf("%s: what was asked about did not reach the model", c.kind)
		}
	}
}
