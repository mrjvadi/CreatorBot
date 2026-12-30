package page

import (
	"strings"
	"testing"
)

func sample() *Page {
	return New("💰", "کیف <پول>").Text("a & b").
		Card(Strong("موجودی", "1.5 TON"), Code("آدرس", "UQ<1")).Card().
		List(Item{"🟢", "ربات", []string{"25 روز مانده"}}).
		Table([]string{"زمان", "مبلغ"}, []string{"دیروز", "3 TON"}).Table([]string{"x"}).
		More("راهنما", "یک", "دو").Warn("مهم").Note("بعد")
}

func TestHTML(t *testing.T) {
	want := strings.Join([]string{
		"<b>💰 کیف &lt;پول&gt;</b>", "\u200fa &amp; b",
		"<blockquote>موجودی: <b>1.5 TON</b>\nآدرس: <code>UQ&lt;1</code></blockquote>",
		"<blockquote>🟢 <b>ربات</b>\n25 روز مانده</blockquote>",
		"<blockquote><b>دیروز</b> · 3 TON</blockquote>",
		"<blockquote expandable><b>راهنما</b>\nیک\nدو</blockquote>", "⚠️ مهم", "<i>بعد</i>",
	}, "\n\n")
	if got := sample().HTML(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRichHasNoBareLineBreaksAndEscapes(t *testing.T) {
	got := sample().Rich()
	for _, want := range []string{"<h3>💰 کیف &lt;پول&gt;</h3>", "<td><b>1.5 TON</b></td>", "<th>زمان</th>",
		"<details><summary>راهنما</summary><p>یک<br>دو</p></details>", "<footer>بعد</footer>"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n") || strings.Contains(got, "<پول>") {
		t.Errorf("raw text in\n%s", got)
	}
}

func TestAPersianPageStaysRightToLeft(t *testing.T) {
	got := New("📤", "برداشت").Text("TON را بفرستید.").
		Card(KVHTML("آدرس", "\n<code>UQ1</code>"), KV("TON", "2")).List(Item{"🟢", "2 TON", nil}).HTML()
	want := "<b>📤 برداشت</b>\n\n\u200fTON را بفرستید.\n\n<blockquote>آدرس: \n<code>UQ1</code>\n\u200fTON: 2</blockquote>\n\n" +
		"<blockquote>\u200f🟢 <b>2 TON</b></blockquote>"
	if strings.ReplaceAll(got, "&lrm;", "") != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := New("", "Wallet").Text("Send TON").HTML(); strings.Contains(got, "\u200f") {
		t.Errorf("an English page was marked: %q", got)
	}
}
