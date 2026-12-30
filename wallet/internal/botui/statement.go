package botui

import (
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// cursor reads «before» and, when present, the page number after a colon
// («41:2»). An old button with only «41» has no page number: 0 hides it.
func cursor(d string) (before int64, pageNo int) {
	a, b, _ := strings.Cut(d, ":")
	before, err := strconv.ParseInt(a, 10, 64)
	if err != nil || before <= 0 {
		return 0, 1
	}
	if n, err := strconv.Atoi(b); err == nil && n > 0 && n < 10000 {
		return before, n
	}
	return before, 0
}

func cursorData(prefix string, next int64, pageNo int) string {
	s := prefix + strconv.FormatInt(next, 10)
	if pageNo > 0 {
		s += ":" + strconv.Itoa(pageNo+1)
	}
	return s
}

func pageNote(p *page.Page, pageNo int) {
	if pageNo > 0 {
		p.Note(sprintf(sPage, fa.Int(int64(pageNo))))
	}
}

// pagerRow is the way to the next and the first page. An inline row is laid
// out left to right whatever the language, and in a right-to-left reader
// "next" is on the left: next first, then first page.
func pagerRow(prefix string, before, next int64, pageNo int) []tg.InlineKeyboardButton {
	var row []tg.InlineKeyboardButton
	if next > 0 {
		row = append(row, botkit.Btn(bNextPage, cursorData(prefix, next, pageNo)))
	}
	if before != 0 {
		row = append(row, botkit.Btn(bFirstPage, prefix+"0"))
	}
	return row
}

func (u *UI) statement(c *botkit.Ctx) error {
	before, pageNo := cursor(c.Data)
	r, err := u.be.Statement(c.Context(), c.UserID, before, stmtPage)
	if err != nil {
		return u.refuse(c, err)
	}
	if len(r.Entries) == 0 {
		return show(c, page.New("📄", tStmtTitle).Text(sStmtEmpty),
			botkit.NewKb().Screen("topup_or_home").Row(u.topupBtn()).Row(botkit.Home("m:home")))
	}
	now := u.now()
	rows := make([][]string, 0, len(r.Entries))
	for _, e := range r.Entries {
		rows = append(rows, statementRow(e, now))
	}
	p := page.New("📄", tStmtTitle).Table([]string{lDate, lWhat, lAmount}, rows...)
	pageNote(p, pageNo)
	kb := botkit.NewKb().Screen("statement").
		Row(pagerRow("st:", before, r.NextBefore, pageNo)...).
		Row(botkit.Home("m:home"))
	return show(c, p, kb)
}
