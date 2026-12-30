package botui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/botkit"
)

// The shape rules of the bot UX guide that can be checked mechanically.
func TestScreensFollowTheGuideShape(t *testing.T) {
	r := newRig(t, Config{TopupAddress: testAddr, CreatorURL: "https://t.me/creatorbot", AdsURL: "https://t.me/adsbot"})
	driveEverything(t, r)
	for _, o := range r.tg.outs() {
		rows := parseButtonRows(t, o.Markup)
		coloured := 0
		for _, row := range rows {
			if len(row) > 3 || (len(row) == 3 && !isChipRow(row)) {
				t.Errorf("row too wide (%d) in:\n%s", len(row), o.Text)
			}
			for _, b := range row {
				if b.Style != "" {
					coloured++
				}
			}
		}
		if coloured > 1 {
			t.Errorf("%d coloured buttons on one screen:\n%s", coloured, o.Text)
		}
		if len(rows) == 0 || o.Chat != alice || strings.Contains(o.Markup, "request_users") {
			continue
		}
		// navigation is last: the menu, a way back, or «انصراف» on a confirm
		last := rows[len(rows)-1]
		okNav := false
		for _, b := range last {
			if b.Data == "m:home" || strings.HasPrefix(b.Text, "↩️") || b.Text == "انصراف" || strings.HasPrefix(b.URL, "https://t.me/") {
				okNav = true
			}
		}
		if !okNav {
			t.Errorf("last row is not navigation in:\n%s\n%s", o.Text, o.Markup)
		}
	}
}

func isChipRow(row []button) bool {
	for _, b := range row {
		if !strings.HasSuffix(b.Text, " TON") {
			return false
		}
	}
	return true
}

func TestMoneyConfirmsAnswerInstantlyAndOldButtonsAnswer(t *testing.T) {
	r := newRig(t, Config{})
	p2pOK(r)
	c := startSend(t, r, "1", func() { r.text(alice, "2002") })
	r.step(2, func() { r.press(alice, tokenButton(t, c.Markup, "sd:ok:")) })
	found := false
	for _, a := range r.tg.answers() {
		if a == "در حال ثبت…" {
			found = true
		}
	}
	if !found {
		t.Errorf("no instant answer: %v", r.tg.answers())
	}
	// a button from some older message: told it is old, and given the menu
	o := r.step(1, func() { r.press(alice, "zz:old:button") })
	has(t, o[0].Text, "کیف پول")
	waitCond(t, func() bool {
		for _, a := range r.tg.answers() {
			if a == staleText {
				return true
			}
		}
		return false
	})
	// the copy-noop fallback answers silently and changes nothing
	n := len(r.tg.outs())
	r.press(alice, botkit.CopyNoop)
	r.press(alice, "m:bal")
	r.tg.waitOuts(n + 1)
	if got := len(r.tg.outs()); got != n+1 {
		t.Errorf("noop produced output: %d", got-n)
	}
}

func writeButtons(t *testing.T, b *strings.Builder, markup string) {
	rows := parseButtonRows(t, markup)
	if len(rows) == 0 {
		if strings.Contains(markup, "remove_keyboard") {
			b.WriteString("_کیبورد پاسخ برداشته می‌شود_\n\n")
		} else {
			b.WriteString("_بدون دکمه_\n\n")
		}
		return
	}
	reply := strings.Contains(markup, `"keyboard"`)
	if reply {
		b.WriteString("کیبورد پاسخ (پایین صفحه):\n\n")
	}
	for i, row := range rows {
		var cells []string
		for _, x := range row {
			c := "`" + x.Text + "`"
			if x.Style != "" {
				c += " [" + x.Style + "]"
			}
			switch {
			case x.Copy != nil:
				c += " {کپی: " + x.Copy.Text + "}"
			case x.URL != "":
				c += " ↗ " + x.URL
			case x.Data != "":
				c += " → " + x.Data
			case x.Pick != nil:
				c += " {انتخاب کاربر}"
			}
			cells = append(cells, c)
		}
		fmt.Fprintf(b, "- ردیف %d: %s\n", i+1, strings.Join(cells, " | "))
	}
	b.WriteString("\n")
}
