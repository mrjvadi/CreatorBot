package publish_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/publish"
	"github.com/mrjvadi/groupwatch/internal/store"
	"github.com/mrjvadi/groupwatch/internal/store/storetest"
)

type bus struct {
	mu  sync.Mutex
	got map[string][]any
}

func (b *bus) Publish(_ context.Context, subject string, payload any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.got == nil {
		b.got = map[string][]any{}
	}
	b.got[subject] = append(b.got[subject], payload)
	return nil
}

type call struct {
	kind  string
	chat  int64
	text  string
	photo string
	opts  tg.SendOpts
}

type fakeTG struct {
	calls   []call
	nextMsg int64
	failN   int     // fail this many sends first
	failErr error   // with this
	deleted []int64 // message ids
	delErr  error
	cleared []int64 // messages whose buttons were removed
	toasts  []string
}

func (f *fakeTG) fail() error {
	if f.failN > 0 {
		f.failN--
		return f.failErr
	}
	return nil
}

func (f *fakeTG) SendMessageOpts(_ context.Context, chat int64, text string, o tg.SendOpts) (tg.Message, error) {
	if err := f.fail(); err != nil {
		return tg.Message{}, err
	}
	f.nextMsg++
	f.calls = append(f.calls, call{kind: "text", chat: chat, text: text, opts: o})
	return tg.Message{MessageID: f.nextMsg}, nil
}

func (f *fakeTG) SendFileOpts(_ context.Context, chat int64, kind, fileID, caption string, o tg.SendOpts) (tg.Message, error) {
	if err := f.fail(); err != nil {
		return tg.Message{}, err
	}
	f.nextMsg++
	f.calls = append(f.calls, call{kind: kind, chat: chat, text: caption, photo: fileID, opts: o})
	return tg.Message{MessageID: f.nextMsg}, nil
}

func (f *fakeTG) DeleteMessage(_ context.Context, _, id int64) error {
	f.deleted = append(f.deleted, id)
	return f.delErr
}

func (f *fakeTG) EditMessageReplyMarkup(_ context.Context, _, id int64, _ *tg.InlineKeyboardMarkup) error {
	f.cleared = append(f.cleared, id)
	return nil
}

func (f *fakeTG) AnswerCallbackQuery(_ context.Context, _, text string, _ bool) error {
	f.toasts = append(f.toasts, text)
	return nil
}

type rig struct {
	p      *publish.Publisher
	st     *store.Store
	tg     *fakeTG
	bus    *bus
	now    time.Time
	sleeps []time.Duration
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: storetest.New(t), tg: &fakeTG{}, bus: &bus{}, now: time.Now().UTC()}
	r.p = publish.New(&publish.Publisher{
		Store: r.st, TG: r.tg, Bus: r.bus, Bot: "777", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:   func() time.Time { return r.now },
		Sleep: func(_ context.Context, d time.Duration) error { r.sleeps = append(r.sleeps, d); return nil },
	})
	if err := r.st.UpsertChat(context.Background(), store.Chat{ID: -1001, Title: "گروه من", Owner: 42, Members: 300, CanPost: true, CanDelete: true}); err != nil {
		t.Fatal(err)
	}
	return r
}

func postReq() publisherv1.PostRequest {
	return publisherv1.PostRequest{
		Key: "k1", Campaign: 9, ChatID: -1001, Link: "https://t.me/+abc", Title: "عنوان", Text: "متن تبلیغ",
		Entities:  []sponsorv1.MessageEntity{{Type: "bold", Offset: 0, Length: 3}},
		ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestPostSendsTheAdWithItsButtonAndReportsIt(t *testing.T) {
	r := newRig(t)
	rep, err := r.p.Post(context.Background(), postReq())
	if err != nil || rep.MessageID != 1 {
		t.Fatalf("reply = %+v, %v", rep, err)
	}
	c := r.tg.calls[0]
	if c.kind != "text" || c.chat != -1001 || c.text != "عنوان\n\nمتن تبلیغ" {
		t.Errorf("call = %+v", c)
	}
	if e := c.opts.CaptionEntities; len(e) != 1 || e[0].Offset != len([]rune("عنوان\n\n")) {
		t.Errorf("entities were not moved past the title: %+v", e)
	}
	btn := c.opts.ReplyMarkup.InlineKeyboard[0][0]
	if btn.URL != "https://t.me/+abc" || btn.Text == "" {
		t.Errorf("button = %+v", btn)
	}
	done := r.bus.got[publisherv1.SubjPostDone]
	if len(done) != 1 || done[0].(publisherv1.PostDone).MessageID != 1 || done[0].(publisherv1.PostDone).Removed {
		t.Errorf("post.done = %+v", done)
	}
}

func TestPostWithAPhotoUsesItAsTheMessage(t *testing.T) {
	r := newRig(t)
	req := postReq()
	req.PhotoURL = "https://cdn.example/a.jpg"
	if _, err := r.p.Post(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c := r.tg.calls[0]; c.kind != "photo" || c.photo != req.PhotoURL {
		t.Errorf("call = %+v", c)
	}
}

func TestPostWithTheSameKeyDoesNotPostTwice(t *testing.T) {
	r := newRig(t)
	a, _ := r.p.Post(context.Background(), postReq())
	b, err := r.p.Post(context.Background(), postReq())
	if err != nil || a.MessageID != b.MessageID || len(r.tg.calls) != 1 {
		t.Errorf("a=%+v b=%+v err=%v calls=%d", a, b, err, len(r.tg.calls))
	}
}

func TestPostWaitsOutATelegramRateLimit(t *testing.T) {
	r := newRig(t)
	r.tg.failN, r.tg.failErr = 2, &tg.APIError{Method: "sendMessage", Code: 429, RetryAfter: 2 * time.Second}
	if _, err := r.p.Post(context.Background(), postReq()); err != nil {
		t.Fatal(err)
	}
	if len(r.sleeps) != 2 || r.sleeps[0] != 2*time.Second {
		t.Errorf("sleeps = %v", r.sleeps)
	}
}

func TestPostGivesUpWhenTheWaitIsTooLong(t *testing.T) {
	r := newRig(t)
	r.tg.failN, r.tg.failErr = 1, &tg.APIError{Method: "sendMessage", Code: 429, RetryAfter: time.Hour}
	_, err := r.p.Post(context.Background(), postReq())
	if errorsv1.CodeOf(err) != errorsv1.CodeResourceExhausted || len(r.sleeps) != 0 {
		t.Errorf("err = %v, sleeps = %v", err, r.sleeps)
	}
}

func TestPostRefusesWithoutAdminRights(t *testing.T) {
	r := newRig(t)
	if err := r.st.Deactivate(context.Background(), -1001); err != nil {
		t.Fatal(err)
	}
	_, err := r.p.Post(context.Background(), postReq())
	if errorsv1.CodeOf(err) != errorsv1.CodeFailedPrecondition || len(r.tg.calls) != 0 {
		t.Errorf("err = %v, calls = %d", err, len(r.tg.calls))
	}
	bad := postReq()
	bad.Link = "https://evil.example/x"
	if _, err := r.p.Post(context.Background(), bad); errorsv1.CodeOf(err) != errorsv1.CodeInvalidArgument {
		t.Errorf("a non-Telegram link was accepted: %v", err)
	}
}

func TestUnpostDeletesAndReportsRemoval(t *testing.T) {
	r := newRig(t)
	rep, err := r.p.Unpost(context.Background(), publisherv1.UnpostRequest{Campaign: 9, ChatID: -1001, MessageID: 5, Reason: "expired"})
	if err != nil || !rep.Removed || len(r.tg.deleted) != 1 || r.tg.deleted[0] != 5 {
		t.Fatalf("rep=%+v err=%v deleted=%v", rep, err, r.tg.deleted)
	}
	d := r.bus.got[publisherv1.SubjPostDone][0].(publisherv1.PostDone)
	if !d.Removed || d.Reason != "expired" || d.MessageID != 5 {
		t.Errorf("post.done = %+v", d)
	}
}

func TestUnpostOfAnAlreadyDeletedMessageIsStillRemoved(t *testing.T) {
	r := newRig(t)
	r.tg.delErr = &tg.APIError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message to delete not found"}
	rep, err := r.p.Unpost(context.Background(), publisherv1.UnpostRequest{Campaign: 9, ChatID: -1001, MessageID: 5})
	if err != nil || !rep.Removed {
		t.Errorf("rep=%+v err=%v", rep, err)
	}
}

func askReq() publisherv1.AskRequest {
	return publisherv1.AskRequest{AskID: "ask-1", Campaign: 9, ChatID: -1001, Owner: 42, ChatTitle: "گروه من",
		Title: "عنوان", Text: "متن", ExpiresAt: time.Now().Add(2 * time.Hour)}
}

func start(t *testing.T, r *rig, user int64) {
	t.Helper()
	m := &tg.Message{Chat: tg.Chat{ID: user, Type: "private"}, From: &tg.User{ID: user}, Text: "/start"}
	if err := r.p.Private(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}

func TestAskBeforeTheOwnerStartedTheBotIsNotDelivered(t *testing.T) {
	r := newRig(t)
	rep, err := r.p.Ask(context.Background(), askReq())
	if err != nil || rep.Delivered || rep.Reason != publisherv1.ReasonNotStarted || len(r.tg.calls) != 0 {
		t.Errorf("rep = %+v, err = %v", rep, err)
	}
}

func TestStartExplainsTheBotInPersianAndOpensTheDoor(t *testing.T) {
	r := newRig(t)
	start(t, r, 42)
	if len(r.tg.calls) != 1 || r.tg.calls[0].chat != 42 || !strings.Contains(r.tg.calls[0].text, "ادمین") {
		t.Fatalf("calls = %+v", r.tg.calls)
	}
	if ok, _ := r.st.OwnerStarted(context.Background(), 42); !ok {
		t.Error("owner not recorded")
	}
	other := &tg.Message{Chat: tg.Chat{ID: 43, Type: "private"}, From: &tg.User{ID: 43}, Text: "hello"}
	_ = r.p.Private(context.Background(), other)
	if len(r.tg.calls) != 1 {
		t.Error("the bot answered a message that was not /start")
	}
}

func TestAskSendsAPreviewAndTheOwnersYesIsPublishedOnce(t *testing.T) {
	r := newRig(t)
	start(t, r, 42)
	rep, err := r.p.Ask(context.Background(), askReq())
	if err != nil || !rep.Delivered {
		t.Fatalf("rep = %+v, err = %v", rep, err)
	}
	c := r.tg.calls[len(r.tg.calls)-1]
	row := c.opts.ReplyMarkup.InlineKeyboard[0]
	if c.chat != 42 || len(row) != 2 || row[0].Text != "بگذار" || row[1].Text != "نه" || !strings.Contains(c.text, "گروه من") {
		t.Fatalf("preview = %+v", c)
	}
	cb := &tg.CallbackQuery{ID: "cb1", From: tg.User{ID: 42}, Data: row[0].CallbackData}
	if err := r.p.Callback(context.Background(), cb); err != nil {
		t.Fatal(err)
	}
	ans := r.bus.got[publisherv1.SubjAskAnswer]
	if len(ans) != 1 || ans[0].(publisherv1.AskAnswer).Answer != publisherv1.AnswerYes || ans[0].(publisherv1.AskAnswer).AskID != "ask-1" {
		t.Fatalf("answers = %+v", ans)
	}
	if err := ans[0].(publisherv1.AskAnswer).Validate(); err != nil {
		t.Error(err)
	}
	_ = r.p.Callback(context.Background(), cb) // a second tap
	if len(r.bus.got[publisherv1.SubjAskAnswer]) != 1 {
		t.Error("a second tap produced a second answer")
	}
	if len(r.tg.cleared) != 1 {
		t.Errorf("buttons cleared %d times", len(r.tg.cleared))
	}
}

func TestSomeoneElsesTapOnTheButtonDoesNothing(t *testing.T) {
	r := newRig(t)
	start(t, r, 42)
	_, _ = r.p.Ask(context.Background(), askReq())
	data := r.tg.calls[len(r.tg.calls)-1].opts.ReplyMarkup.InlineKeyboard[0][1].CallbackData
	if err := r.p.Callback(context.Background(), &tg.CallbackQuery{ID: "x", From: tg.User{ID: 99}, Data: data}); err != nil {
		t.Fatal(err)
	}
	if len(r.bus.got[publisherv1.SubjAskAnswer]) != 0 {
		t.Error("a stranger answered")
	}
}

func TestAskForAnotherPersonsGroupIsRefused(t *testing.T) {
	r := newRig(t)
	req := askReq()
	req.Owner = 7
	if _, err := r.p.Ask(context.Background(), req); errorsv1.CodeOf(err) != errorsv1.CodePermissionDenied {
		t.Errorf("err = %v", err)
	}
}

func TestABlockedOwnerIsReported(t *testing.T) {
	r := newRig(t)
	start(t, r, 42)
	r.tg.failN, r.tg.failErr = 1, &tg.APIError{Method: "sendMessage", Code: 403, Description: "Forbidden: bot was blocked by the user"}
	rep, err := r.p.Ask(context.Background(), askReq())
	if err != nil || rep.Delivered || rep.Reason != publisherv1.ReasonBlocked {
		t.Errorf("rep = %+v, err = %v", rep, err)
	}
	r.tg.failN = 0
	if rep, err = r.p.Ask(context.Background(), askReq()); err != nil || !rep.Delivered { // a later retry works
		t.Errorf("retry rep = %+v, err = %v", rep, err)
	}
}

func TestAnUnansweredAskExpiresAndIsSkipped(t *testing.T) {
	r := newRig(t)
	start(t, r, 42)
	req := askReq()
	if _, err := r.p.Ask(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	r.now = req.ExpiresAt.Add(time.Minute)
	r.p.Expire(context.Background())
	ans := r.bus.got[publisherv1.SubjAskAnswer]
	if len(ans) != 1 || ans[0].(publisherv1.AskAnswer).Answer != publisherv1.AnswerExpired {
		t.Fatalf("answers = %+v", ans)
	}
	r.p.Expire(context.Background())
	if len(r.bus.got[publisherv1.SubjAskAnswer]) != 1 {
		t.Error("an expired ask was announced twice")
	}
}
