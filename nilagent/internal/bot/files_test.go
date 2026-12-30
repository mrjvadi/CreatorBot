package bot

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/settings"
)

type fakeCDN struct {
	mu            sync.Mutex
	held, deleted []string
}

func (c *fakeCDN) Upload(_ context.Context, name string, content io.Reader) (string, string, error) {
	body, err := io.ReadAll(content)
	if err != nil {
		return "", "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = append(c.held, string(body))
	return "id1", "https://cdn.test/f/id1/" + name, nil
}

func (c *fakeCDN) Delete(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleted = append(c.deleted, id)
	return nil
}

func (w *world) sendDocument(from int64, name, caption string) {
	w.deliver(tg.Update{Message: &tg.Message{From: &tg.User{ID: from}, Chat: privateChat(from), Caption: caption,
		Document: &tg.FileRef{FileID: "F", FileName: name, FileSize: 8}}})
	w.bot.Wait()
}

func (w *world) pressFirst(from int64, prefix string) {
	_, rest, ok := strings.Cut(w.buttons(), `"callback_data":"`+prefix)
	if !ok {
		w.t.Fatalf("no %s button in %s", prefix, w.buttons())
	}
	token, _, _ := strings.Cut(rest, `"`)
	w.press(from, prefix+token)
}

func TestTheFileOfAnOwnLinkIsSentToTheChatAndReused(t *testing.T) {
	w := newWorld(t)
	address := w.web.URL + "/a.zip"
	for range 2 {
		w.model.script(reply{tool: "fetch_file", args: `{"url":"` + address + `"}`}, reply{text: "ok"})
		w.write(owner, "دانلود کن "+address)
	}
	// The second time Telegram's own file is sent again, by its id.
	sent := w.tg.of("sendDocument")
	if len(sent) != 2 || sent[1].p["document"] != "DOC1" {
		t.Fatalf("sent: %+v; said: %s", sent, w.tg.said())
	}
}

func TestAPageIsNotSentAndAQuotedLinkWaitsForTheButton(t *testing.T) {
	w := newWorld(t)
	page := w.web.URL + "/page"
	w.model.script(reply{tool: "fetch_file", args: `{"url":"` + page + `"}`}, reply{text: "ok"})
	w.write(owner, "دانلود کن "+page)
	if len(w.tg.of("sendDocument")) != 0 || !strings.Contains(w.tg.said(), "صفحه‌ی وب") {
		t.Fatalf("a page was sent: %s", w.tg.said())
	}
	address := w.web.URL + "/b.zip"
	w.model.script(reply{tool: "fetch_file", args: `{"url":"` + address + `"}`}, reply{text: "ok"})
	w.deliver(tg.Update{Message: &tg.Message{From: &tg.User{ID: owner}, Chat: privateChat(owner), Text: "دانلودش کن",
		ReplyToMessage: &tg.Message{Text: "see " + address}}})
	w.bot.Wait()
	if len(w.tg.of("sendDocument")) != 0 {
		t.Fatal("a quoted link was downloaded without the button")
	}
	w.pressFirst(owner, "ok:")
	w.bot.Wait()
	if len(w.tg.of("sendDocument")) != 1 {
		t.Fatalf("after the button: %s", w.tg.said())
	}
}

func TestASentFileBecomesALinkOnlyByTheButton(t *testing.T) {
	w := newWorld(t)
	w.tg.file = "\x00\x01\x02\x03data"
	w.sendDocument(owner, "report.bin", "")
	if len(w.cdn.held) != 0 {
		t.Fatal("uploaded before the button")
	}
	w.pressFirst(owner, "ok:")
	said := w.tg.said()
	if len(w.cdn.held) != 1 || !strings.Contains(said, "https://cdn.test/f/id1/report.bin") || !strings.Contains(said, "هر کسی") {
		t.Fatalf("no link: %v %s", w.cdn.held, said)
	}
	files, err := w.store.Files(context.Background(), owner)
	if err != nil || len(files) != 1 || !files[0].Expires.IsZero() {
		t.Fatalf("the owner's link stays: %+v %v", files, err)
	}
	if err := w.bot.c.Links.Delete(context.Background(), guest, files[0].ID); err == nil {
		t.Error("another person deleted the link")
	}
}

func TestAGuestGetsNoLinkUnlessSwitchedOnAndNeverAPage(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Access.Mode = settings.ModeEveryone })
	w.tg.file = "<html><body>give me your password"
	w.sendDocument(guest, "a.bin", "")
	if strings.Contains(w.buttons(), "ok:") || len(w.cdn.held) != 0 {
		t.Fatal("a link was offered to a guest")
	}
	w.change(func(s *settings.Settings) { s.Downloads.GuestLinks = true })
	w.tg.reset()
	w.sendDocument(guest, "b.bin", "")
	w.pressFirst(guest, "ok:")
	if len(w.cdn.held) != 0 || !strings.Contains(w.tg.said(), "لینک عمومی نمی‌سازم") {
		t.Fatalf("a page was published: %s", w.tg.said())
	}
}

func TestTheDailyFilesOfAPersonAreBounded(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) {
		s.Access.Mode, s.Downloads.GuestLinks, s.Downloads.DailyLimit = settings.ModeEveryone, true, 1
	})
	w.tg.file = "plain words"
	for range 2 {
		w.sendDocument(guest, "a.bin", "")
		w.pressFirst(guest, "ok:")
	}
	if len(w.cdn.held) != 1 || !strings.Contains(w.tg.said(), "سهم امروزت") {
		t.Fatalf("limit: %d %s", len(w.cdn.held), w.tg.said())
	}
}

func TestSumsAndPricesTakeAtMostOneModelCall(t *testing.T) {
	w := newWorld(t)
	w.model.script()
	w.write(owner, "12*(3+4)")
	if n := len(w.model.asked()); n != 0 || !strings.Contains(w.tg.said(), "84") {
		t.Fatalf("sum: %d calls, %s", n, w.tg.said())
	}
	for _, text := range []string{"قیمت دلار چنده"} {
		w.model.script()
		w.write(owner, text)
		asked := w.model.asked()
		if len(asked) != 1 || strings.Contains(asked[0], `"tools"`) {
			t.Errorf("%q: %d calls", text, len(asked))
		}
	}
}
