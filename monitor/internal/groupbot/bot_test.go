package groupbot_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/groupbot"
	"github.com/mrjvadi/monitor/internal/lang"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/testdb"
)

const (
	owner, helper, stranger, customer = 10, 11, 66, 500
	group, otherGroup                 = -100, -200
)

var now = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

type said struct {
	chat int64
	text string
	kb   *tg.InlineKeyboardMarkup
}

// chat is a fake Telegram.
type chat struct {
	sent, edited []said
	answers      []string
}

func (c *chat) Send(_ context.Context, id, _ int64, text string, kb *tg.InlineKeyboardMarkup) error {
	c.sent = append(c.sent, said{id, text, kb})
	return nil
}

func (c *chat) Edit(_ context.Context, id, _ int64, text string, kb *tg.InlineKeyboardMarkup) error {
	c.edited = append(c.edited, said{id, text, kb})
	return nil
}

func (c *chat) Answer(_ context.Context, _, text string) error {
	c.answers = append(c.answers, text)
	return nil
}

// directory is a fake creator.
type directory struct {
	bots     []creator.Bot
	err      error
	asked    []int64
	checked  []string
	restarts []string
	refuse   error
}

func (d *directory) Check(_ context.Context, id string) (creatorv1.CheckReply, error) {
	d.checked = append(d.checked, id)
	return creatorv1.CheckReply{Instance: id, Steps: []creatorv1.CheckStep{
		{Step: creatorv1.StepContainer, Result: creatorv1.ResultOK},
		{Step: creatorv1.StepTelegram, Result: creatorv1.ResultBad, Code: creatorv1.CodeStepBadToken},
		{Step: "newer", Result: creatorv1.ResultUnknown, Code: "new_code"},
	}}, d.refuse
}

func (d *directory) Restart(_ context.Context, id, operator string) error {
	d.restarts = append(d.restarts, id+" "+operator)
	return d.refuse
}

func (d *directory) Names(_ context.Context, ids []string) map[string]creator.Named {
	out := map[string]creator.Named{}
	for _, id := range ids {
		for _, b := range d.bots {
			if b.ID == id {
				out[id] = creator.Named{Username: b.Username, Owner: b.Owner}
			}
		}
	}
	return out
}

func (d *directory) Bots(_ context.Context, user int64) ([]creator.Bot, error) {
	d.asked = append(d.asked, user)
	return d.bots, d.err
}

func (d *directory) Bot(_ context.Context, id string) (creator.Bot, error) {
	for _, b := range d.bots {
		if b.ID == id {
			return b, d.err
		}
	}
	return creator.Bot{}, errors.New("not found")
}

func (d *directory) Find(_ context.Context, _ string) ([]creator.Bot, error) { return d.bots, d.err }

type rig struct {
	t     *testing.T
	store *store.Store
	chat  *chat
	dir   *directory
	bot   *groupbot.Bot
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.New(t).AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	bundle, err := lang.New(quiet)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, store: st, chat: &chat{}, dir: &directory{bots: []creator.Bot{{
		ID: "inst:a", Owner: "500", Username: "shop_bot", Product: "uploader", Version: "1.2.0", Health: "healthy",
		ExpiresAt: now.Add(72 * time.Hour),
	}}}}
	r.bot = &groupbot.Bot{Store: st, Chat: r.chat, Directory: r.dir, Lang: bundle.Printer("en"), Owner: owner,
		Username: "watch_bot", Now: func() time.Time { return now }, Log: quiet}
	r.must(st.SetPeople(ctx, monitorv1.Recipients{Chats: []int64{group}, Allowed: []int64{helper}}))
	return r
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func message(user, in int64, text string) *tg.Message {
	kind := "supergroup"
	if in > 0 {
		kind = "private"
	}
	return &tg.Message{MessageID: 7, From: &tg.User{ID: user, Username: "u" + strconv.FormatInt(user, 10)},
		Chat: tg.Chat{ID: in, Type: kind}, Text: text, Date: now.Unix()}
}

// send delivers a message and returns what the bot said to it.
func (r *rig) send(m *tg.Message) []said {
	before := len(r.chat.sent)
	r.bot.Handle(context.Background(), tg.Update{Message: m})
	return r.chat.sent[before:]
}

// one expects exactly one answer holding every part.
func (r *rig) one(m *tg.Message, parts ...string) said {
	r.t.Helper()
	got := r.send(m)
	if len(got) != 1 {
		r.t.Fatalf("%q: %d answers %+v", m.Text, len(got), got)
	}
	for _, p := range parts {
		if !strings.Contains(got[0].text, p) {
			r.t.Fatalf("%q: answer lacks %q: %q", m.Text, p, got[0].text)
		}
	}
	return got[0]
}

func (r *rig) press(user, in int64, data string) {
	r.bot.Handle(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: "q", From: tg.User{ID: user}, Data: data, Message: message(1, in, ""),
	}})
}

// failure puts one error of the customer's bot in the store.
func (r *rig) failure(message, detail string) {
	r.t.Helper()
	ctx := context.Background()
	r.must(r.store.See(ctx, now, []store.Seen{{ID: "bot:inst:a", Kind: "bot", Name: "inst:a", Server: "s1", State: "running"}}))
	r.must(r.store.Ingest(ctx, "s1", now, []store.Container{{Component: "bot:inst:a", Source: "uploader",
		Container: monitorv1.Container{Name: "inst-x", Mark: now, Events: []monitorv1.LogEvent{
			{Kind: monitorv1.EventError, Message: message, Error: detail, Count: 2, First: now, Last: now},
		}}}}))
}

func (r *rig) alert(key, kind string, args map[string]string) string {
	r.t.Helper()
	ctx := context.Background()
	r.must(r.store.Open(ctx, key, kind, monitorv1.SeverityUrgent, args, now))
	open, err := r.store.OpenAlerts(ctx)
	r.must(err)
	for _, a := range open {
		if a.Key == key {
			return strconv.FormatInt(a.ID, 10)
		}
	}
	r.t.Fatal("alert not opened")
	return ""
}

func TestOnlyListedPeopleInListedChatsAreAnswered(t *testing.T) {
	r := newRig(t)
	for name, m := range map[string]*tg.Message{
		"stranger in the group":     message(stranger, group, "/status"),
		"helper in another group":   message(helper, otherGroup, "/status"),
		"owner in another group":    message(owner, otherGroup, "/status"),
		"helper in private":         message(helper, helper, "/status"),
		"stranger in private":       message(stranger, stranger, "/help"),
		"another bot's command":     message(owner, group, "/status@other_bot"),
		"not a command":             message(owner, group, "status"),
		"a command sent while down": {From: &tg.User{ID: owner}, Chat: tg.Chat{ID: group}, Text: "/status", Date: now.Add(-time.Hour).Unix()},
	} {
		if got := r.send(m); len(got) != 0 {
			t.Errorf("%s was answered: %+v", name, got)
		}
	}
	r.one(message(helper, group, "/help"), "/check")
	r.one(message(owner, owner, "/status@Watch_Bot"), "Platform status")
	anon := message(1087968824, group, "/check 500")
	anon.SenderChat = &tg.Chat{ID: group}
	r.one(anon, "as yourself")
	anon.Chat.ID = otherGroup
	if got := r.send(anon); len(got) != 0 {
		t.Fatalf("%+v", got)
	}

	id := r.alert("service:walletd", "service", map[string]string{"name": "walletd", "state": "down"})
	r.press(stranger, group, "s:"+id)
	r.press(helper, otherGroup, "s:"+id)
	a, err := r.store.OpenAlerts(context.Background())
	r.must(err)
	if a[0].AckedBy != "" || strings.Join(r.chat.answers, "") != "" {
		t.Fatalf("a stranger acted: %+v %q", a[0], r.chat.answers)
	}
	actions, err := r.store.Actions(context.Background(), 20, 0)
	r.must(err)
	if len(actions) != 2 || actions[1].UserID != helper || actions[1].Action != "/help" {
		t.Fatalf("%+v", actions)
	}
}

func TestCheckShowsAPersonsBotsAndNothingPrivate(t *testing.T) {
	r := newRig(t)
	r.failure("getUpdates failed", "401 unauthorized")
	reply := message(helper, group, "/check")
	reply.ReplyToMessage = message(customer, group, "my bot is dead, password hunter2")
	got := r.one(reply, "@shop_bot", "uploader 1.2.0", "🟢", "Telegram rejects its token", "Users: unknown", "3 days left")
	if strings.Contains(got.text, "hunter2") || r.dir.asked[0] != customer {
		t.Fatalf("%q %v", got.text, r.dir.asked)
	}
	// The person replied to is known by name from then on.
	r.one(message(helper, group, "/check @U500"), "@shop_bot")
	r.one(message(helper, group, "/check @nobody"), "not seen @nobody")
	r.one(message(helper, group, "/check 500"), "@shop_bot")
	r.one(message(helper, group, "/check"), "Reply to a person")
	r.one(message(helper, group, "/bot inst:a"), "inst:a", "Subscription")
	r.one(message(helper, group, "/bot shop"), "@shop_bot")
	r.press(helper, group, "b:inst:a")
	if last := r.chat.sent[len(r.chat.sent)-1]; !strings.Contains(last.text, "Telegram rejects its token") {
		t.Fatalf("%q", last.text)
	}

	r.dir.bots = nil
	r.one(message(helper, group, "/check 500"), "no bots")
	r.dir.err = errors.New("no permission")
	r.one(message(helper, group, "/check 500"), "Creator did not answer")

	r.must(r.store.SetSwitch(context.Background(), "check", false))
	if got := r.send(message(helper, group, "/check 500")); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	r.must(r.store.SetSwitch(context.Background(), "bot", false))
	if got := r.send(message(owner, group, "/help")); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestStatusAndErrors(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.one(message(helper, group, "/errors"), "No open errors")
	r.failure("query failed", "postgres: connection refused")
	r.must(r.store.Beat(ctx, "s1", now, 8000, 4000))
	r.must(r.store.See(ctx, now, []store.Seen{{ID: "svc:walletd", Kind: "service", Name: "walletd", State: "exited"}}))
	id := r.alert("service:walletd", "service", map[string]string{"name": "walletd", "state": "exited"})
	got := r.one(message(helper, group, "/status"), "Server s1", "Down: walletd", "Bots running: 1 of 1", "Open alerts: 1")
	if got.kb == nil || got.kb.InlineKeyboard[0][0].CallbackData != "d:"+id {
		t.Fatalf("%+v", got.kb)
	}
	list := r.one(message(helper, group, "/errors"), "uploader", "a database problem", "2 times")
	r.press(helper, group, list.kb.InlineKeyboard[0][0].CallbackData)
	r.press(helper, group, "d:"+id)
	detail, component := r.chat.sent[len(r.chat.sent)-2].text, r.chat.sent[len(r.chat.sent)-1].text
	if !strings.Contains(detail, "query failed") || !strings.Contains(detail, "Bots hit: 1") || !strings.Contains(component, "exited") {
		t.Fatalf("%q\n%q", detail, component)
	}
}

func TestSmallActionsAreConfirmedByWhoAskedAndRecorded(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.failure("job failed", "boom")
	list, err := r.store.Errors(ctx, monitorv1.ErrorsOpen, "", 1, 0)
	r.must(err)
	group1 := strconv.FormatInt(list.Items[0].ID, 10)
	id := r.alert("error:"+group1, "error", map[string]string{"id": group1, "source": "uploader", "message": "job failed", "count": "2"})
	open := func() store.Alert {
		t.Helper()
		a, err := r.store.OpenAlerts(ctx)
		r.must(err)
		return a[0]
	}

	r.press(helper, group, "m:"+id+":8")
	question := r.chat.sent[len(r.chat.sent)-1]
	yes := question.kb.InlineKeyboard[0][0].CallbackData
	if !open().MutedUntil.IsZero() || !strings.Contains(question.text, "8 hours") {
		t.Fatalf("muted before the confirmation: %q", question.text)
	}
	r.press(owner, group, yes)
	if !open().MutedUntil.IsZero() {
		t.Fatal("somebody else confirmed")
	}
	r.press(helper, group, yes)
	if got := open().MutedUntil; !got.Equal(now.Add(8 * time.Hour)) {
		t.Fatal(got)
	}
	r.press(helper, group, "m:"+id+":99")

	r.press(helper, group, "s:"+id)
	if open().AckedBy != "tg:11" {
		t.Fatalf("%+v", open())
	}
	r.press(helper, group, "r:"+id)
	r.press(helper, group, "x:11") // keep it
	r.press(helper, group, "yr:"+id+":11")
	after, err := r.store.Error(ctx, list.Items[0].ID)
	r.must(err)
	if after.ResolvedAt.IsZero() {
		t.Fatal("not resolved")
	}
	// Whoever is taken off the list can no longer finish what they started.
	r.must(r.store.SetPeople(ctx, monitorv1.Recipients{Chats: []int64{group}}))
	answers := len(r.chat.edited)
	r.press(helper, group, "yr:"+id+":11")
	if len(r.chat.edited) != answers {
		t.Fatal("acted after losing access")
	}
	actions, err := r.store.Actions(ctx, 50, 0)
	r.must(err)
	var did []string
	for _, a := range actions {
		did = append(did, a.Action+"="+a.Result)
		if a.UserID != helper {
			t.Fatalf("%+v", a)
		}
	}
	want := "button yr=ok button x=ok button r=ok button s=ok button m=failed button ym=ok button m=ok"
	if strings.Join(did, " ") != want {
		t.Fatal(did)
	}
}

func TestForgettingARemovedService(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	see := func(state string) {
		r.must(r.store.See(ctx, now, []store.Seen{{ID: "svc:oldd", Kind: "service", Name: "oldd", State: state}}))
	}
	confirm := func() string {
		r.one(message(helper, group, "/forget oldd"), "oldd")
		r.press(helper, group, "yf:oldd:11")
		return r.chat.edited[len(r.chat.edited)-1].text
	}
	if !strings.Contains(confirm(), "No such service") {
		t.Fatal("forgot what was never there")
	}
	see("exited")
	if !strings.Contains(confirm(), "still has a container") {
		t.Fatal("forgot a container that exists")
	}
	see("missing")
	r.alert("service:oldd", "service", map[string]string{"name": "oldd", "state": "missing"})
	if !strings.Contains(confirm(), "no longer watched") {
		t.Fatal(r.chat.edited)
	}
	components, err := r.store.Components(ctx)
	r.must(err)
	open, err := r.store.OpenAlerts(ctx)
	r.must(err)
	all, err := r.store.Alerts(ctx, false, 10, 0)
	r.must(err)
	if len(components) != 0 || len(open) != 0 || all.Items[0].Args["outcome"] != "forgotten" {
		t.Fatalf("%+v %+v %+v", components, open, all)
	}
	r.one(message(helper, group, "/forget ../x"), "Send /forget")
}

func TestAlertButtonsFitTheProblem(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	bundle, err := lang.New(quiet)
	if err != nil {
		t.Fatal(err)
	}
	p := bundle.Printer("en")
	data := func(a monitorv1.Alert) string {
		var out []string
		if kb := groupbot.AlertButtons(p, a, "https://panel.example"); kb != nil {
			for _, row := range kb.InlineKeyboard {
				for _, b := range row {
					out = append(out, b.CallbackData+b.URL)
				}
			}
		}
		return strings.Join(out, " ")
	}
	got := data(monitorv1.Alert{ID: 3, Kind: "service", Args: map[string]string{"name": "walletd", "state": "missing"}})
	if got != "s:3 d:3 m:3:1 m:3:8 m:3:24 f:walletd https://panel.example" {
		t.Fatal(got)
	}
	got = data(monitorv1.Alert{ID: 4, Kind: "error", AckedBy: "tg:1", Args: map[string]string{}})
	if got != "d:4 m:4:1 m:4:8 m:4:24 r:4 https://panel.example" {
		t.Fatal(got)
	}
	if got = data(monitorv1.Alert{ID: 5, Kind: "error", ResolvedAt: now}); got != "" {
		t.Fatal(got)
	}
}
