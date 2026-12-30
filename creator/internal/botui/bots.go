package botui

import (
	"context"
	"net/url"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/lang"
)

// publicRef is the only name of a bot a customer is shown: its public uuid.
// A creator that predates the public id gives none, and the internal id is
// the fallback so nothing breaks while the two are deployed out of step.
func publicRef(i creatorv1.Instance) string {
	if i.PublicID != "" {
		return i.PublicID
	}
	return i.ID
}

func botName(i creatorv1.Instance) string {
	switch {
	case i.Title != "" && i.Username != "":
		return lang.T("bot.name_user", lang.V{"title": i.Title, "username": i.Username})
	case i.Username != "":
		return "@" + i.Username
	case i.Title != "":
		return i.Title
	}
	return lang.T("bot.unnamed")
}

// shortName is a bot's own name alone; its @username stands on its page.
func shortName(i creatorv1.Instance) string {
	if t := strings.TrimSpace(i.Title); t != "" {
		return t
	}
	return botName(i)
}

func (u *UI) onBots(c *botkit.Ctx) error {
	l, err := u.be.Instances(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	kb := botkit.NewKb().Screen("bots_list")
	if len(l.Items) == 0 {
		kb.Screen("shop_home").Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop))
		navHome(kb)
		return c.EditScreen(page.New("🤖", lang.T("bots.title")).Text(lang.T("bots.empty")).Note(lang.T("bots.empty_note")), kb)
	}
	now := u.now()
	for _, i := range l.Items {
		if btn, ok := idBtn(dotOf(i, now)+" "+shortName(i), cbBot, i.ID); ok {
			kb.Pack(btn)
		}
	}
	navHome(kb)
	return c.EditScreen(botList(l.Items, now), kb)
}

// maxListed is how many bots the list describes one by one. A longer list
// describes only those that need the owner; the buttons name them all.
const maxListed = 5

func botList(items []creatorv1.Instance, now time.Time) *page.Page {
	care := 0
	for _, i := range items {
		if needsCare(i, now) {
			care++
		}
	}
	sc := page.New("🤖", lang.T("bots.title")).Text(lang.T("bots.count", lang.V{"count": len(items)}))
	if care > 0 {
		sc.Warn(lang.T("bots.care", lang.V{"count": care}))
	}
	var listed []page.Item
	for _, i := range items {
		if len(items) > maxListed && !needsCare(i, now) {
			continue
		}
		state := stateLine(i, now)
		if dotOf(i, now) == fa.DotActive {
			state = leftText(i, now) // the green dot already says it runs
		}
		listed = append(listed, page.Item{Mark: dotOf(i, now), Name: shortName(i),
			Facts: []string{lang.T("bots.fact", lang.V{"product": productText(i), "state": state})}})
	}
	return sc.List(listed...).Note(lang.T("bots.pick"))
}

// isPublicID reports whether s is a canonical lowercase uuid.
func isPublicID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f'):
			return false
		}
	}
	return true
}

// openBotByPublicID opens the sender's own bot named by its public uuid. The
// list is the sender's alone, so "not yours" is "not there".
func (u *UI) openBotByPublicID(c *botkit.Ctx, pub string) error {
	l, err := u.be.Instances(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	for _, i := range l.Items {
		if i.PublicID == pub {
			return show(c, u.botPage(i, ""), u.botKeys(i))
		}
	}
	return u.home(c, "⚠️ "+lang.T("bot.not_found"))
}

func (u *UI) onBot(c *botkit.Ctx) error { return u.openBot(c, c.Data) }

// openBot shows one instance. The id comes from a button or a link; the daemon
// answers only for the sender's own, and "not yours" looks like "not there".
func (u *UI) openBot(c *botkit.Ctx, id string) error {
	i, err := u.be.Instance(c.Context(), id, UserRef(c.UserID))
	if err != nil {
		if isNotFound(err) {
			return u.home(c, "⚠️ "+lang.T("bot.not_found"))
		}
		return err
	}
	return show(c, u.botPage(i, ""), u.botKeys(i))
}

// botPage is one bot's page: its state first, then the details. lead is the
// result shown above them, if any.
func (u *UI) botPage(i creatorv1.Instance, lead string) *page.Page {
	now := u.now()
	sc := page.New("🤖", shortName(i))
	if lead != "" {
		sc.Text(lead)
	}
	sc.Text(dotOf(i, now) + " " + stateLine(i, now))
	var rows []page.Row
	if i.Username != "" {
		rows = append(rows, page.KV(lang.T("label.id"), "@"+i.Username))
	}
	rows = append(rows, page.KV(lang.T("label.kind"), productText(i)), page.KV(lang.T("label.plan"), planText(i)))
	if hasDate(i.ExpiresAt) {
		rows = append(rows, page.Strong(lang.T("label.end"), fa.Date(i.ExpiresAt)))
	}
	if !i.Free && i.Price.Minor > 0 {
		rows = append(rows, page.KV(lang.T("label.renew_price"), money(i.Price)))
	}
	sc.Card(append(rows, page.KV(lang.T("label.auto"), autoRenewText(i, u.autoRenew)))...)
	if i.Failure != "" {
		sc.Warn(lang.T("bot.failure"))
	}
	if h := u.renewHint(i, now); h != "" {
		sc.Note(h)
	}
	return sc
}

// renewHint tells the owner to renew by hand when nothing will do it for them.
func (u *UI) renewHint(i creatorv1.Instance, now time.Time) string {
	if !i.Renewable || i.Cancelled || u.autoRenew {
		return ""
	}
	switch ph, _ := termOf(i, now); ph {
	case phaseNone:
		return ""
	case phaseGrace:
		return lang.T("bot.hint_grace")
	case phaseExpired:
		return lang.T("bot.hint_expired")
	}
	return lang.T("bot.hint_soon")
}

func (u *UI) botKeys(i creatorv1.Instance) *botkit.Kb {
	kb := botkit.NewKb().Screen("bot")
	if b, ok := idPrimary(lang.T("btn.renew"), cbRenew, i.ID); ok {
		kb.Row(b)
	}
	if b, ok := u.autoRenewBtn(i); ok {
		kb.Pack(b)
	}
	if i.PublicURL != "" {
		if cb, err := botkit.CopyBtnErr(lang.T("btn.copy_web"), i.PublicURL); err == nil {
			kb.Pack(cb)
		}
	}
	if b, ok := u.manageBtn(i); ok {
		kb.Pack(b)
	}
	if rb, ok := idBtn(lang.T("btn.refresh"), cbBot, i.ID); ok {
		return kb.Row(rb, botkit.Back(cbBots))
	}
	return kb.Row(botkit.Back(cbBots))
}

// autoRenewBtn turns automatic renewal off, or back on while the term lasts.
func (u *UI) autoRenewBtn(i creatorv1.Instance) (tg.InlineKeyboardButton, bool) {
	switch {
	case i.Cancelled && u.now().Before(i.ExpiresAt) && u.open("cb:"+cbResume):
		return idBtn(lang.T("btn.auto_on"), cbResume, i.ID)
	case !i.Cancelled && i.Renewable:
		return idBtn(lang.T("btn.auto_off"), cbCancel, i.ID)
	}
	return tg.InlineKeyboardButton{}, false
}

// manageBtn opens the bot in the web panel. A one-time entry link is minted
// when the button is pressed, not on every render of the page.
func (u *UI) manageBtn(i creatorv1.Instance) (tg.InlineKeyboardButton, bool) {
	label := lang.T("btn.manage")
	switch {
	case !u.open("cb:" + cbPanelEnter): // the operator closed the panel entry
		return tg.InlineKeyboardButton{}, false
	case u.panelAuth != nil && i.PublicID != "":
		return idBtn(label, cbPanelEnter, i.ID)
	}
	return u.panelBtn(label, "/bots/"+url.PathEscape(publicRef(i)))
}

// confirmBot loads the sender's instance for a confirm screen.
func (u *UI) ownBot(c *botkit.Ctx) (creatorv1.Instance, bool, error) {
	i, err := u.be.Instance(c.Context(), c.Data, UserRef(c.UserID))
	if err != nil {
		if isNotFound(err) {
			return i, false, u.home(c, "⚠️ "+lang.T("bot.not_found"))
		}
		return i, false, err
	}
	return i, true, nil
}

type instPayload struct {
	Instance string          `json:"instance"`
	Price    creatorv1.Money `json:"price"`
}

func (u *UI) onRenew(c *botkit.Ctx) error {
	i, ok, err := u.ownBot(c)
	if !ok {
		return err
	}
	bal, err := u.be.Balance(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	price := cost(i.Free, i.Price)
	sc := page.New("♻️", lang.T("renew.title", lang.V{"name": shortName(i)}))
	rows := []page.Row{page.KV(lang.T("label.current_end"), termText(i, u.now())),
		page.KV(lang.T("label.balance"), balanceText(bal))}
	kb := botkit.NewKb().Screen("renew")
	if covers, known := enough(bal, i.Price); !i.Free && known && !covers {
		sc.Card(append(rows, page.KV(lang.T("label.cost"), price),
			page.Strong(lang.T("label.short"), missingText(bal, i.Price)))...).
			Warn(lang.T("funds.renew"))
		if t, ok := u.topupBtn(); ok {
			kb.Row(t)
		}
	} else {
		data, err := c.IssueToken(cbRenewOK, "renew", instPayload{Instance: i.ID, Price: i.Price})
		if err != nil {
			return err
		}
		rows = append(rows, page.Strong(lang.T("label.cost"), price))
		if after, ok := afterText(bal, i.Price, i.Free); ok {
			rows = append(rows, page.KV(lang.T("label.after_renew"), after))
		}
		effect, label := lang.T("renew.effect"), lang.T("btn.pay_renew", lang.V{"price": price})
		if i.Free {
			effect, label = lang.T("renew.effect_free"), lang.T("btn.renew_free")
		}
		sc.Card(rows...).Text(effect).Note(lang.T("confirm.valid", lang.V{"minutes": u.confirmMinutes()}))
		kb.Row(botkit.BtnSuccess(label, data))
	}
	if back, ok := idBtn(lang.T("btn.back"), cbBot, i.ID); ok {
		kb.Row(back)
	}
	return c.EditScreen(sc, kb)
}

func (u *UI) onRenewOK(c *botkit.Ctx) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	var p instPayload
	if red.Action != "renew" || red.Decode(&p) != nil {
		return botkit.ErrExpired
	}
	_ = c.Answer(lang.T("toast.saving"), false)
	restore := func(cause error) error {
		if rerr := c.Bot.Tokens().Restore(c.Context(), red); rerr != nil {
			c.Log.Warn("could not give the confirm token back")
		}
		return cause
	}
	cur, err := u.be.Instance(c.Context(), p.Instance, UserRef(c.UserID))
	if err != nil {
		if unsure(err) {
			return restore(err)
		}
		return u.home(c, "⚠️ "+lang.T("bot.not_found"))
	}
	if cur.Price != p.Price {
		return c.EditScreen(u.botPage(cur, "⚠️ "+lang.T("renew.changed")), u.botKeys(cur))
	}
	res, err := u.be.Renew(c.Context(), creatorv1.RenewRequest{User: UserRef(c.UserID), Instance: p.Instance, Key: red.Key})
	if err != nil {
		if unsure(err) {
			return u.askAgain(c, red, retryRenew, err)
		}
		return c.EditScreen(errPage(u.humanize(c, err)).Text(lang.T("nothing_taken")), botsKb())
	}
	return u.showPurchase(c, res)
}

func botsKb() *botkit.Kb {
	return botkit.NewKb().Screen("bots_home").Row(botkit.Btn(lang.T("btn.bots"), cbBots), botkit.Home(cbHome))
}

// renewal toggles: a confirm screen, then a token-guarded command.

func (u *UI) renewalConfirm(c *botkit.Ctx, action, prefix, icon, title, line, yes string) error {
	i, ok, err := u.ownBot(c)
	if !ok {
		return err
	}
	data, err := c.IssueToken(prefix, action, instPayload{Instance: i.ID})
	if err != nil {
		return err
	}
	kb := botkit.NewKb().Screen("auto_confirm").Row(botkit.Btn(yes, data))
	if back, ok := idBtn(lang.T("btn.cancel"), cbBot, i.ID); ok {
		kb.Row(back)
	}
	sc := page.New(icon, title).Text(line).
		Card(page.KV(lang.T("label.bot"), botName(i)), page.KV(lang.T("label.end_short"), termText(i, u.now())))
	return c.EditScreen(sc, kb)
}

func (u *UI) onCancel(c *botkit.Ctx) error {
	return u.renewalConfirm(c, "renewal.cancel", cbCancelOK, "⏸", lang.T("auto.off_title"), lang.T("auto.off_text"), lang.T("btn.do_auto_off"))
}

func (u *UI) onResume(c *botkit.Ctx) error {
	line := lang.T("auto.on_text")
	if !u.autoRenew { // never promise a renewal nothing performs
		line = lang.T("auto.on_text_later")
	}
	return u.renewalConfirm(c, "renewal.resume", cbResumeOK, "▶️", lang.T("auto.on_title"), line, lang.T("btn.do_auto_on"))
}

func (u *UI) onCancelOK(c *botkit.Ctx) error {
	return u.renewalDo(c, "renewal.cancel", u.be.RenewalCancel, "✅ "+lang.T("auto.off_done"))
}

func (u *UI) onResumeOK(c *botkit.Ctx) error {
	return u.renewalDo(c, "renewal.resume", u.be.RenewalResume, "✅ "+lang.T("auto.on_done"))
}

func (u *UI) renewalDo(c *botkit.Ctx, action string, call func(ctx context.Context, user, instance string) (creatorv1.Instance, error), done string) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	var p instPayload
	if red.Action != action || red.Decode(&p) != nil {
		return botkit.ErrExpired
	}
	i, err := call(c.Context(), UserRef(c.UserID), p.Instance)
	if err != nil {
		if unsure(err) {
			if rerr := c.Bot.Tokens().Restore(c.Context(), red); rerr != nil {
				c.Log.Warn("could not give the confirm token back")
			}
			return err
		}
		return c.EditScreen(errPage(u.humanize(c, err)), botsKb())
	}
	_ = c.Answer(lang.T("toast.saved"), false)
	return c.EditScreen(u.botPage(i, done), u.botKeys(i))
}
