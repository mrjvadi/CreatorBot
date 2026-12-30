package botui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
)

type screen struct {
	name string
	o    out
}

// render walks the whole bot once, with the rich form or without.
func render(t *testing.T, rich bool) []screen {
	t.Helper()
	cfg := Config{TopupAddress: testAddr, CreatorURL: "https://t.me/creatorbot", AdsURL: "https://t.me/adsbot"}
	sender := botkit.Sender{Rich: func() bool { return rich }}
	r := newRig(t, cfg, sender)
	driveEverything(t, r)
	var all []screen
	for i, o := range r.tg.outs() {
		name := r.nameOf(i)
		if o.Chat != alice {
			name = "اعلان: دریافت انتقال"
		}
		all = append(all, screen{name, o})
	}
	all = append(all, firstRuns(t, sender)...)
	r2 := newRig(t, Config{}, sender)
	r2.be.pending = []walletv1.Notice{sentNotice(1, alice), rejectedNotice(2, alice, "آدرس مقصد با حساب شما نمی‌خواند"),
		{ID: 3, TelegramID: alice, Kind: walletv1.NoticeRefund, Payload: walletv1.NoticePayload{Amount: ton(2e9)}}}
	n := notifierFor(r2)
	n.Out = r2.bot.Sender()
	n.Once(t.Context())
	names := []string{"اعلان: برداشت ارسال شد", "اعلان: برداشت رد شد", "اعلان: برگشت مبلغ"}
	for i, o := range r2.tg.outs() {
		all = append(all, screen{names[i], o})
	}
	return all
}

// firstRuns is the bot before anything is set up: an empty wallet, a top-up
// with no address configured, and a start that could not be recorded.
func firstRuns(t *testing.T, sender botkit.Sender) []screen {
	t.Helper()
	r := newRig(t, Config{}, sender)
	r.be.balance = func(int64) (walletv1.BalanceReply, error) { return walletv1.BalanceReply{}, nil }
	empty := r.say("اولین شروع با کیف پول خالی", "/start")
	off := r.open("شارژ وقتی راه‌اندازی نشده", "m:topup")
	r.be.startErr = errorsv1.New(errorsv1.CodeUnavailable, "down")
	failed := r.say("ثبت شروع ناموفق", "/start")
	return []screen{{"اولین شروع با کیف پول خالی", empty}, {"شارژ وقتی راه‌اندازی نشده", off[0]}, {"ثبت شروع ناموفق", failed}}
}

// volatile is what differs between two showings of one screen: confirm tokens
// and support codes.
var volatile = regexp.MustCompile(`((sd|wd|wc|tp):(ok|re):[^"]+)|<code>[0-9a-f]{8}</code>`)

// unique keeps the first showing of each screen.
func unique(screens []screen) []screen {
	seen := map[string]bool{}
	var out []screen
	for _, s := range screens {
		key := volatile.ReplaceAllString(s.o.Text+s.o.Markup, "")
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}

// TestWriteScreensDoc renders every screen through the fake Bot API and writes
// the review file docs/bot-screens.md: the text, then the buttons row by row
// with their style. Regenerated on every run. With BOTSHOTS_DIR set it also
// writes wallet.json there, with the rich form of each screen.
func TestWriteScreensDoc(t *testing.T) {
	all := render(t, false)
	screens := unique(all)
	var b strings.Builder
	b.WriteString("# صفحه‌های walletbot (خروجی خودکار)\n\n" +
		"تولیدشده توسط `TestWriteScreensDoc` از اجرای واقعی همهٔ جریان‌ها روی Bot API جعلی. دستی ویرایش نکنید.\n" +
		"قالب: متن پیام (HTML تلگرام)، سپس دکمه‌ها ردیف‌به‌ردیف؛ `[primary]`/`[success]`/`[danger]` رنگ دکمه است،\n" +
		"`{کپی: …}` دکمهٔ کپی، `→ داده` مقدار callback، `↗ لینک` دکمهٔ URL.\n\n")
	for i, s := range screens {
		kind := "پیام جدید"
		if s.o.Edit {
			kind = "ویرایش پیام قبلی"
		}
		if s.o.Chat != alice {
			kind += "، برای گیرنده"
		}
		fmt.Fprintf(&b, "## %d. %s (%s)\n\n```\n%s\n```\n\n", i+1, s.name, kind, s.o.Text)
		writeButtons(t, &b, s.o.Markup)
	}
	path := filepath.Join("..", "..", "docs", "bot-screens.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("BOTSHOTS_DIR"); dir != "" {
		writeShots(t, dir, all)
	}
}

type shotButton struct {
	Text  string `json:"text"`
	Style string `json:"style"`
	Kind  string `json:"kind"`
}

type shot struct {
	Name string         `json:"name"`
	HTML string         `json:"html"`
	Rich string         `json:"rich"`
	Rows [][]shotButton `json:"rows"`
}

func writeShots(t *testing.T, dir string, plain []screen) {
	t.Helper()
	rich := render(t, true)
	if len(rich) != len(plain) {
		t.Fatalf("%d rich screens for %d plain ones", len(rich), len(plain))
	}
	// the two walks show the same screens in the same order
	var shots []shot
	seen := map[string]bool{}
	for i, s := range plain {
		key := volatile.ReplaceAllString(s.o.Text+s.o.Markup, "")
		if seen[key] {
			continue
		}
		seen[key] = true
		sh := shot{Name: s.name, HTML: s.o.Text, Rich: rich[i].o.Rich, Rows: [][]shotButton{}}
		for _, row := range parseButtonRows(t, s.o.Markup) {
			var cells []shotButton
			for _, x := range row {
				cells = append(cells, shotButton{x.Text, x.Style, kindOf(x)})
			}
			sh.Rows = append(sh.Rows, cells)
		}
		shots = append(shots, sh)
	}
	raw, err := json.MarshalIndent(map[string]any{"bot": "کیف پول", "screens": shots}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wallet.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func kindOf(b button) string {
	switch {
	case b.Copy != nil:
		return "copy"
	case b.URL != "":
		return "url"
	case b.Data != "":
		return "callback"
	case b.Pick != nil:
		return "request_users"
	}
	return "text"
}
