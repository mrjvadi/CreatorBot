package watch_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/report"
	"github.com/mrjvadi/groupwatch/internal/score"
	"github.com/mrjvadi/groupwatch/internal/store"
	"github.com/mrjvadi/groupwatch/internal/store/storetest"
	"github.com/mrjvadi/groupwatch/internal/watch"
)

const botID = 777

type sent struct {
	subject string
	payload any
}

type bus struct {
	mu   sync.Mutex
	sent []sent
}

func (b *bus) Publish(_ context.Context, subject string, payload any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent = append(b.sent, sent{subject, payload})
	return nil
}

func (b *bus) all(subject string) []any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []any
	for _, s := range b.sent {
		if s.subject == subject {
			out = append(out, s.payload)
		}
	}
	return out
}

type fakeTG struct {
	count int
	err   error
}

func (f fakeTG) GetChatMemberCount(context.Context, int64) (int, error) { return f.count, f.err }

type rig struct {
	w   *watch.Watcher
	st  *store.Store
	bus *bus
	now time.Time
}

func newRig(t *testing.T, tgc fakeTG) *rig {
	t.Helper()
	r := &rig{st: storetest.New(t), bus: &bus{}, now: time.Now().UTC()}
	r.w = watch.New(&watch.Watcher{Store: r.st, Bus: r.bus, TG: tgc, Bot: fmt.Sprint(botID), BotID: botID, NewIDFloor: 1000,
		Now: func() time.Time { return r.now }})
	return r
}

func group(id int64) tg.Chat {
	return tg.Chat{ID: id, Type: "supergroup", Title: "گروه من"}
}

func adminUpdate(chat tg.Chat, owner int64) *tg.ChatMemberUpdated {
	return &tg.ChatMemberUpdated{
		Chat: chat, From: tg.User{ID: owner}, Date: time.Now().Unix(),
		OldChatMember: tg.ChatMember{Status: "left"},
		NewChatMember: tg.ChatMember{Status: "administrator", CanDeleteMessages: true, User: tg.User{ID: botID, IsBot: true}},
	}
}

func (r *rig) addGroup(t *testing.T, id, owner int64) {
	t.Helper()
	if err := r.w.MyChatMember(context.Background(), adminUpdate(group(id), owner)); err != nil {
		t.Fatal(err)
	}
}

func TestBotMadeAdminInAGroupIsReported(t *testing.T) {
	r := newRig(t, fakeTG{count: 321})
	r.addGroup(t, -1001, 42)
	evs := r.bus.all(publisherv1.SubjChatSeen)
	if len(evs) != 1 {
		t.Fatalf("chat.seen events = %d", len(evs))
	}
	ev := evs[0].(publisherv1.ChatSeen)
	if ev.Change != publisherv1.SeenAdded || ev.AddedBy != 42 || ev.Members != 321 || ev.Kind != publisherv1.KindGroup ||
		ev.BotKind != publisherv1.BotGroup || ev.Bot != "777" || !ev.CanPost || !ev.CanDelete {
		t.Errorf("event = %+v", ev)
	}
	c, err := r.st.Chat(context.Background(), -1001)
	if err != nil || c.Owner != 42 || !c.Active {
		t.Errorf("chat = %+v, %v", c, err)
	}
}

func TestChannelsAndPrivateChatsAreIgnored(t *testing.T) {
	r := newRig(t, fakeTG{count: 5000})
	for _, typ := range []string{"channel", "private"} {
		u := adminUpdate(tg.Chat{ID: -2002, Type: typ}, 42)
		if err := r.w.MyChatMember(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(r.bus.all(publisherv1.SubjChatSeen)); n != 0 {
		t.Errorf("%d events for a channel", n)
	}
	if r.w.Tracked(-2002) {
		t.Error("a channel is tracked")
	}
	if _, err := r.st.Chat(context.Background(), -2002); !store.IsNotFound(err) {
		t.Errorf("a channel was stored: %v", err)
	}
}

func TestRightsChangeKeepsTheOwnerAndRemovalDeactivates(t *testing.T) {
	r := newRig(t, fakeTG{count: 10})
	r.addGroup(t, -1001, 42)
	u := adminUpdate(group(-1001), 99) // another admin edits the bot's rights
	u.OldChatMember, u.NewChatMember.CanDeleteMessages = u.NewChatMember, false
	if err := r.w.MyChatMember(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	c, _ := r.st.Chat(context.Background(), -1001)
	if c.Owner != 42 || c.CanDelete {
		t.Errorf("chat = %+v", c)
	}
	rm := &tg.ChatMemberUpdated{Chat: group(-1001), From: tg.User{ID: 42}, Date: time.Now().Unix(),
		OldChatMember: u.NewChatMember, NewChatMember: tg.ChatMember{Status: "kicked"}}
	if err := r.w.MyChatMember(context.Background(), rm); err != nil {
		t.Fatal(err)
	}
	evs := r.bus.all(publisherv1.SubjChatSeen)
	last := evs[len(evs)-1].(publisherv1.ChatSeen)
	if len(evs) != 3 || last.Change != publisherv1.SeenRemoved || r.w.Tracked(-1001) {
		t.Errorf("events = %d, last = %+v, tracked = %v", len(evs), last, r.w.Tracked(-1001))
	}
}

func msg(chat int64, from int64, date time.Time, text string) *tg.Message {
	return &tg.Message{Chat: group(chat), From: &tg.User{ID: from, FirstName: "x"}, Date: date.Unix(), Text: text}
}

const secret = "رمزمحرمانهٔ‌هزارویک"

func TestMessagesBecomeNumbersAndNoTextIsStored(t *testing.T) {
	r := newRig(t, fakeTG{count: 100})
	r.addGroup(t, -1001, 42)
	ctx := context.Background()
	for i := 0; i < 30; i++ {
		m := msg(-1001, int64(1+i%5), r.now, fmt.Sprintf("سلام این یک پیام آزمایشی است %s شماره%d", secret, i))
		if i%3 == 0 {
			m.ReplyToMessage = &tg.Message{From: &tg.User{ID: 2}}
		}
		if err := r.w.Message(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	sums, err := r.st.Segments(ctx, -1001, report.DayOf(r.now), report.DayOf(r.now))
	if err != nil || len(sums) != 1 || sums[0].Messages != 30 || sums[0].Replies != 8 {
		t.Fatalf("segments = %+v, %v", sums, err)
	}
	assertNoText(t, r.st, secret, "آزمایشی", "سلام")
	hs, _ := r.st.RecentHashes(ctx, -1001, r.now)
	if len(hs) != 30 {
		t.Errorf("hashes = %d, want 30 distinct", len(hs))
	}
}

// assertNoText dumps every row of every table as JSON and looks for words.
func assertNoText(t *testing.T, st *store.Store, words ...string) {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `select table_name from information_schema.tables where table_schema='public'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	for _, tbl := range tables {
		dump, err := st.Pool().Query(context.Background(), fmt.Sprintf(`select row_to_json(x)::text from %s x`, tbl))
		if err != nil {
			t.Fatal(err)
		}
		for dump.Next() {
			var s string
			if err := dump.Scan(&s); err != nil {
				t.Fatal(err)
			}
			for _, w := range words {
				if strings.Contains(s, w) {
					t.Errorf("table %s holds message text %q: %s", tbl, w, s)
				}
			}
		}
		dump.Close()
	}
}

func TestBotsChannelsAndOtherChatsAreNotMeasured(t *testing.T) {
	r := newRig(t, fakeTG{count: 100})
	r.addGroup(t, -1001, 42)
	ctx := context.Background()
	anon := msg(-1001, 1, r.now, "از طرف کانال")
	anon.SenderChat = &tg.Chat{ID: -5, Type: "channel"}
	bot := msg(-1001, 3, r.now, "سلام")
	bot.From.IsBot = true
	other := msg(-9999, 4, r.now, "گروهی که ادمینش نیستیم")
	for _, m := range []*tg.Message{anon, bot, other, msg(-1001, 5, r.now, "پیام واقعی")} {
		if err := r.w.Message(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	_ = r.w.Flush(ctx)
	sums, _ := r.st.Segments(ctx, -1001, report.DayOf(r.now), report.DayOf(r.now))
	if len(sums) != 1 || sums[0].Messages != 1 {
		t.Errorf("segments = %+v", sums)
	}
	if sums, _ := r.st.Segments(ctx, -9999, "2000-01-01", "2100-01-01"); len(sums) != 0 {
		t.Error("an untracked chat was measured")
	}
}

func TestJoinsAndLeavesFeedTheMembershipFacts(t *testing.T) {
	r := newRig(t, fakeTG{count: 100})
	r.addGroup(t, -1001, 42)
	ctx := context.Background()
	join := &tg.Message{Chat: group(-1001), Date: r.now.Unix(), NewChatMembers: []tg.User{
		{ID: 5000, FirstName: "new"}, {ID: 5001, IsBot: true}, {ID: 5, FirstName: "Deleted Account"}, {ID: botID}}}
	if err := r.w.Message(ctx, join); err != nil {
		t.Fatal(err)
	}
	cm := &tg.ChatMemberUpdated{Chat: group(-1001), Date: r.now.Unix(),
		OldChatMember: tg.ChatMember{Status: "left"}, NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: 5002}}}
	if err := r.w.ChatMember(ctx, cm); err != nil {
		t.Fatal(err)
	}
	left := &tg.Message{Chat: group(-1001), Date: r.now.Unix(), LeftChatMember: &tg.User{ID: 5001}}
	if err := r.w.Message(ctx, left); err != nil {
		t.Fatal(err)
	}
	f, err := r.st.Facts(ctx, -1001, "2000-01-01", "2100-01-01", r.now.Add(-time.Hour), r.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if f.Joiners != 4 || f.NewIDs != 3 || f.Deleted != 1 || f.Bots != 0 { // the bot left again; the watcher itself is not counted
		t.Errorf("facts = %+v", f)
	}
}

func fill(t *testing.T, r *rig, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		m := msg(-1001, int64(1+i%20), r.now.Add(time.Duration(i%10)*time.Hour-5*time.Hour), fmt.Sprintf("حرف زدن درباره موضوع شماره%d و کلمات مختلف دیگر", i))
		if i%4 == 0 {
			m.ReplyToMessage = &tg.Message{From: &tg.User{ID: int64(1 + (i+3)%20)}}
		}
		if err := r.w.Message(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDailyReportPublishesTheComputedScore(t *testing.T) {
	r := newRig(t, fakeTG{count: 200})
	r.addGroup(t, -1001, 42)
	fill(t, r, 120)
	r.now = r.now.Add(25 * time.Hour) // the next Tehran day; the messages are "yesterday"
	r.w.ReportDaily(context.Background())
	evs := r.bus.all(publisherv1.SubjGroupActivity)
	if len(evs) != 1 {
		t.Fatalf("group.activity events = %d", len(evs))
	}
	ev := evs[0].(publisherv1.GroupActivity)
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	if ev.Messages != 120 || ev.Senders7d != 20 || ev.ChatID != -1001 || ev.Bot != "777" || ev.Members != 200 {
		t.Errorf("report = %+v", ev)
	}
	chat, _ := r.st.Chat(context.Background(), -1001)
	want, err := report.Builder{Store: r.st, Bot: "777"}.Build(context.Background(), chat, ev.Day)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Score != want.Score || len(ev.Factors) != len(score.Weights()) || len(ev.Reasons) == 1 && ev.Reasons[0] == score.ReasonFewMessages {
		t.Errorf("score = %d (%d factors, reasons %v), want %d", ev.Score, len(ev.Factors), ev.Reasons, want.Score)
	}
	if ev.ReplyShare < 0.2 || ev.ReplyShare > 0.3 {
		t.Errorf("reply share = %v", ev.ReplyShare)
	}
	r.w.ReportDaily(context.Background()) // idempotent
	if n := len(r.bus.all(publisherv1.SubjGroupActivity)); n != 1 {
		t.Errorf("the same day was reported %d times", n)
	}
}

func TestAQuietDayGetsTheNeutralScoreAndItsReason(t *testing.T) {
	r := newRig(t, fakeTG{count: 200})
	r.addGroup(t, -1001, 42)
	for i := 0; i < 3; i++ {
		_ = r.w.Message(context.Background(), msg(-1001, int64(i+1), r.now, "سلام به همه"))
	}
	r.now = r.now.Add(25 * time.Hour)
	r.w.ReportDaily(context.Background())
	ev := r.bus.all(publisherv1.SubjGroupActivity)[0].(publisherv1.GroupActivity)
	if ev.Score != score.NeutralScore || len(ev.Reasons) != 1 || ev.Reasons[0] != score.ReasonFewMessages {
		t.Errorf("report = %+v", ev)
	}
}

func TestAGroupAddedTodayHasNoYesterdayToReport(t *testing.T) {
	r := newRig(t, fakeTG{count: 200})
	r.addGroup(t, -1001, 42)
	r.w.ReportDaily(context.Background())
	if n := len(r.bus.all(publisherv1.SubjGroupActivity)); n != 0 {
		t.Errorf("%d reports for a group added today", n)
	}
}

func TestMemberSamplesArePublishedAndALostChatIsReportedRemoved(t *testing.T) {
	r := newRig(t, fakeTG{count: 250})
	r.addGroup(t, -1001, 42)
	r.w.SampleMembers(context.Background())
	ms := r.bus.all(publisherv1.SubjChatMembers)
	if len(ms) != 1 || ms[0].(publisherv1.ChatMembers).Members != 250 {
		t.Fatalf("samples = %+v", ms)
	}
	r.w = watch.New(&watch.Watcher{Store: r.st, Bus: r.bus, BotID: botID, Bot: "777",
		TG: fakeTG{err: &tg.APIError{Method: "getChatMemberCount", Code: 403, Description: "Forbidden: bot was kicked"}}})
	if err := r.w.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.w.SampleMembers(context.Background())
	seen := r.bus.all(publisherv1.SubjChatSeen)
	if last := seen[len(seen)-1].(publisherv1.ChatSeen); last.Change != publisherv1.SeenRemoved || r.w.Tracked(-1001) {
		t.Errorf("last = %+v", last)
	}
}
