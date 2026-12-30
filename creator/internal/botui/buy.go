package botui

import (
	"cmp"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"

	"github.com/mrjvadi/creator/internal/lang"
)

const flowBuy = "buy"

// buyFlow is the conversation state while the bot waits for the token. It holds
// no secret: only which plan, and which message to keep editing.
type buyFlow struct {
	Plan   string `json:"plan"`
	Prompt int64  `json:"prompt"`
}

// buyPayload is what the confirm button stands for, kept server side under a
// botkit token (10-minute default; creatorbot sets 5). Sealed is the rented
// bot's token, AES-GCM encrypted (seal.go) and bound to this user and plan; it
// is the only form in which the token exists in Redis, and it is deleted when
// the button is pressed (GETDEL) or the token expires.
type buyPayload struct {
	Plan     string          `json:"plan"`
	Price    creatorv1.Money `json:"price"`
	Free     bool            `json:"free"`
	Title    string          `json:"title"`
	Username string          `json:"username"`
	Sealed   string          `json:"sealed"`
}

func aad(user int64, plan string) string { return strconv.FormatInt(user, 10) + "|" + plan }

func (u *UI) deleteMessage(c *botkit.Ctx) bool {
	if c.Message == nil {
		return false
	}
	if err := c.Bot.Sender().API.DeleteMessage(c.Context(), c.ChatID, c.Message.MessageID); err != nil {
		c.Log.Warn("could not delete the user's message") // no message text, no error text
		return false
	}
	return true
}

func deletedNote(ok bool) string {
	if ok {
		return lang.T("buy.deleted")
	}
	return lang.T("buy.not_deleted")
}

// tokenProblem is why the last message was not accepted as a token.
type tokenProblem struct {
	text    string
	deleted bool // the message that carried it is gone from the chat
}

// promptPage asks for the token; bad is set after a refused message.
func promptPage(prod creatorv1.Product, pl creatorv1.Plan, bad *tokenProblem) *page.Page {
	sc := page.New("🛍", lang.T("buy.title", lang.V{"plan": lang.PlanName(prod.Title, pl.Title)}))
	if bad != nil {
		sc.Warn(bad.text)
	}
	sc.Text(lang.T("buy.what", lang.V{"product": lang.ProductName(prod.Slug, prod.Title), "price": priceText(pl)})).
		TextHTML(lang.T("buy.steps")).
		More(lang.T("buy.have_bot"), lang.T("buy.have_bot_how"))
	switch {
	case bad == nil:
		return sc.Note(lang.T("buy.privacy"))
	case !bad.deleted:
		return sc.Warn(deletedNote(false))
	}
	return sc.Note(deletedNote(true))
}

func promptKb() *botkit.Kb {
	return botkit.NewKb().Screen("prompt").Row(botkit.Btn(lang.T("btn.cancel"), cbHome))
}

func (u *UI) onBuy(c *botkit.Ctx) error {
	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		return err
	}
	prod, pl, ok := findPlan(cat, c.Data)
	if !ok {
		return u.home(c, "⚠️ "+lang.T("plan.not_found"))
	}
	if err := c.SetFlow(flowBuy, buyFlow{Plan: pl.ID, Prompt: c.MsgID}); err != nil {
		return err
	}
	return c.EditScreen(promptPage(prod, pl, nil), promptKb())
}

func (u *UI) step(c *botkit.Ctx, f botkit.Flow) error {
	if f.Name == flowBuy {
		return u.buyToken(c, f)
	}
	return nil
}

func (u *UI) buyToken(c *botkit.Ctx, f botkit.Flow) error {
	var fl buyFlow
	if err := f.Decode(&fl); err != nil || fl.Plan == "" {
		_ = c.ClearFlow()
		return c.Expired()
	}
	// First thing, before anything can fail: the message goes.
	token := strings.TrimSpace(c.Text())
	deleted := u.deleteMessage(c)
	sender := c.Bot.Sender()
	edit := func(msg int64, sc *page.Page, kb *botkit.Kb) error {
		return sender.EditOrSendScreen(c.Context(), c.ChatID, msg, sc, kb)
	}

	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		token = ""
		return err
	}
	prod, pl, ok := findPlan(cat, fl.Plan)
	if !ok {
		token = ""
		_ = c.ClearFlow()
		sc := page.New("⚠️", lang.T("buy.gone_title")).Text(lang.T("buy.gone"))
		return c.ReplyScreen(sc.Note(deletedNote(deleted)),
			botkit.NewKb().Screen("shop_home").Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop)).Row(botkit.Home(cbHome)))
	}
	retry := func(key string) error {
		_ = c.SetFlow(flowBuy, fl) // keep the flow alive for another try
		return edit(fl.Prompt, promptPage(prod, pl, &tokenProblem{text: lang.T(key), deleted: deleted}), promptKb())
	}
	me, problem := u.checkToken(c, token)
	if problem != "" {
		token = ""
		return retry(problem)
	}
	bal, err := u.be.Balance(c.Context(), UserRef(c.UserID))
	if err != nil {
		token = ""
		return err
	}
	title := truncate(cmp.Or(me.Title, me.Username), 80)

	covers, known := enough(bal, pl.Price)
	if !pl.Free && known && !covers {
		token = ""
		_ = c.ClearFlow()
		return edit(fl.Prompt, shortPage(bal, pl, deleted), u.shortKb())
	}

	sealed, err := u.seal.seal(token, aad(c.UserID, pl.ID))
	token = ""
	if err != nil {
		return err
	}
	return u.offerBuy(c, fl.Prompt, bal, prod, pl, buyPayload{Plan: pl.ID, Price: pl.Price, Free: pl.Free, Title: title, Username: me.Username, Sealed: sealed}, deleted)
}

// offerBuy puts what the confirm button stands for behind a single-use token
// and shows it.
func (u *UI) offerBuy(c *botkit.Ctx, prompt int64, bal walletv1.BalanceReply, prod creatorv1.Product, pl creatorv1.Plan, p buyPayload, deleted bool) error {
	data, err := c.IssueToken(cbBuyOK, "buy", p)
	if err != nil {
		return err
	}
	_ = c.ClearFlow()
	sc := u.confirmPage(bal, prod, pl, lang.T("bot.name_user", lang.V{"title": p.Title, "username": p.Username}), deleted)
	label := lang.T("btn.pay_build", lang.V{"price": priceText(pl)})
	if pl.Free {
		label = lang.T("btn.build_free")
	}
	kb := botkit.NewKb().Screen("confirm_buy").Row(botkit.BtnSuccess(label, data)).Row(botkit.Btn(lang.T("btn.cancel"), cbHome))
	return c.Bot.Sender().EditOrSendScreen(c.Context(), c.ChatID, prompt, sc, kb)
}

// checkToken asks Telegram whose token this is; problem is the message key of
// why it was not accepted, empty when it was.
func (u *UI) checkToken(c *botkit.Ctx, token string) (me BotInfo, problem string) {
	switch {
	case token == "":
		return me, "buy.err_text"
	case !LooksLikeToken(token):
		return me, "buy.err_shape"
	}
	me, err := u.tokens.Check(c.Context(), token)
	switch {
	case errors.Is(err, ErrBadToken):
		return me, "buy.err_refused"
	case err != nil:
		return me, "buy.err_down"
	}
	return me, ""
}

// shortPage says how much is missing for a plan.
func shortPage(bal walletv1.BalanceReply, pl creatorv1.Plan, deleted bool) *page.Page {
	sc := page.New("⚠️", lang.T("funds.title")).Text(lang.T("funds.buy")).
		Card(page.Strong(lang.T("label.short"), missingText(bal, pl.Price)),
			page.KV(lang.T("label.price"), priceText(pl)),
			page.KV(lang.T("label.balance"), balanceText(bal)))
	if !deleted {
		return sc.Warn(deletedNote(false))
	}
	return sc.Note(deletedNote(true))
}

func (u *UI) shortKb() *botkit.Kb {
	kb := botkit.NewKb().Screen("short")
	if b, ok := u.topupBtn(); ok {
		kb.Row(b)
	}
	return kb.Row(botkit.Btn(lang.T("btn.shop"), cbShop), botkit.Home(cbHome))
}

// confirmPage is what the pay button stands for.
func (u *UI) confirmPage(bal walletv1.BalanceReply, prod creatorv1.Product, pl creatorv1.Plan, bot string, deleted bool) *page.Page {
	plan := lang.T("value.plan_of", lang.V{"product": lang.ProductName(prod.Slug, prod.Title), "plan": lang.PlanName(prod.Title, pl.Title)})
	rows := []page.Row{page.Strong(lang.T("label.price"), priceText(pl)),
		page.KV(lang.T("label.bot"), bot), page.KV(lang.T("label.plan"), plan)}
	if after, ok := afterText(bal, pl.Price, pl.Free); ok {
		rows = append(rows, page.KV(lang.T("label.after_buy"), after))
	} else {
		rows = append(rows, page.KV(lang.T("label.balance"), balanceText(bal)))
	}
	note := lang.T("confirm.paid")
	if pl.Free {
		note = lang.T("confirm.free")
	}
	sc := page.New("✅", lang.T("confirm.title")).Card(rows...).Text(note)
	valid := lang.T("confirm.valid", lang.V{"minutes": u.confirmMinutes()})
	if !deleted {
		return sc.Warn(deletedNote(false)).Note(valid)
	}
	return sc.Note(deletedNote(true) + " " + valid)
}

// confirmMinutes is how long a confirm button lives; creatorbot sets it to 5.
func (u *UI) confirmMinutes() int { return 5 }

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func (u *UI) onBuyOK(c *botkit.Ctx) error {
	red, err := c.RedeemToken() // single use, this user only
	if err != nil {
		return err
	}
	var p buyPayload
	if red.Action != "buy" || red.Decode(&p) != nil {
		return botkit.ErrExpired
	}
	token, err := u.seal.open(p.Sealed, aad(c.UserID, p.Plan))
	if err != nil {
		return botkit.ErrExpired
	}
	_ = c.Answer(lang.T("toast.saving"), false)
	restore := func(cause error) error {
		if rerr := c.Bot.Tokens().Restore(c.Context(), red); rerr != nil {
			c.Log.Warn("could not give the confirm token back")
		}
		return cause
	}
	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		return restore(err)
	}
	_, pl, ok := findPlan(cat, p.Plan)
	if !ok || pl.Price != p.Price || pl.Free != p.Free {
		sc := page.New("⚠️", lang.T("changed.title")).Text(lang.T("changed.text")).Note(lang.T("changed.note"))
		return c.EditScreen(sc, botkit.NewKb().Screen("shop_home").Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop)).Row(botkit.Home(cbHome)))
	}
	settings, _ := json.Marshal(map[string]string{"bot_token": token})
	token = ""
	res, err := u.be.Purchase(c.Context(), creatorv1.PurchaseRequest{
		User: UserRef(c.UserID), Plan: p.Plan, Title: p.Title, Username: p.Username,
		Settings: settings, Key: red.Key,
	})
	if err != nil {
		if unsure(err) {
			return u.askAgain(c, red, retryBuy, err) // same key, no second charge
		}
		return c.EditScreen(errPage(u.humanize(c, err)).Text(lang.T("nothing_taken")), u.afterRefusalKb())
	}
	return u.showPurchase(c, res)
}

// humanize is Humanize with the guide's label for the tracking id.
func (u *UI) humanize(c *botkit.Ctx, err error) string {
	text, _ := botkit.Humanize(c.Log, u.ErrTable(), err)
	return strings.Replace(text, botkit.ErrIDLabel, lang.T("error.tracking"), 1)
}

func (u *UI) afterRefusalKb() *botkit.Kb {
	return botkit.NewKb().Screen("after_refusal").Row(botkit.Btn(lang.T("btn.shop"), cbShop), botkit.Btn(lang.T("btn.bots"), cbBots)).Row(botkit.Home(cbHome))
}

// ── progress ───────────────────────────────────────────────────────────────

// showPurchase turns the pressed message into the purchase's state: the result
// of a confirm and the receipt are one message.
func (u *UI) showPurchase(c *botkit.Ctx, p creatorv1.Purchase) error {
	sc, kb := u.purchaseScreen(p)
	return c.EditScreen(sc, kb)
}

// purchaseCard is what was bought, and the amount when there is one.
func purchaseCard(p creatorv1.Purchase) []page.Row {
	who := "@" + p.Username
	if p.Username == "" {
		who = p.Title
	}
	rows := []page.Row{page.KV(lang.T("label.bot"), who), page.KV(lang.T("label.plan"), purchaseName(p))}
	if !p.Free && p.Price.Minor > 0 {
		rows = append(rows, page.Strong(lang.T("label.amount"), money(p.Price)))
	}
	return rows
}

func (u *UI) purchaseScreen(p creatorv1.Purchase) (*page.Page, *botkit.Kb) {
	switch p.State {
	case "requested", "held", "provisioning":
		return runningScreen(p)
	case "completed":
		return doneScreen(p)
	case "refused":
		return u.refusedScreen(p)
	}
	return failedScreen(p)
}

// byKind picks the words of a new bot or of a renewal.
func byKind(p creatorv1.Purchase, key string) string {
	if p.Kind == "renewal" {
		return lang.T(key + ".renew")
	}
	return lang.T(key + ".build")
}

func runningScreen(p creatorv1.Purchase) (*page.Page, *botkit.Kb) {
	kb := botkit.NewKb().Screen("running")
	if b, ok := idPrimary(lang.T("btn.refresh"), cbStatus, p.ID); ok {
		kb.Row(b)
	}
	kb.Row(botkit.Btn(lang.T("btn.purchases"), cbPurchases+"0"), botkit.Home(cbHome))
	return page.New("⌛", byKind(p, "progress")).Card(purchaseCard(p)...).Note(lang.T("progress.note")), kb
}

func doneScreen(p creatorv1.Purchase) (*page.Page, *botkit.Kb) {
	kb := botkit.NewKb().Screen("done_build")
	sc := page.New("✅", byKind(p, "done"))
	if p.Kind == "renewal" {
		kb.Screen("done_renew")
		if b, ok := idBtn(lang.T("btn.to_bot"), cbBot, p.Instance); ok && p.Instance != "" {
			kb.Row(b)
		}
		return sc.Card(purchaseCard(p)...), navHome(kb)
	}
	if l, err := botkit.DeepLink(p.Username, ""); p.Username != "" && err == nil {
		b := botkit.URLBtn(lang.T("btn.open_bot"), l)
		b.Style = botkit.StylePrimary
		kb.Row(b)
		sc.Text(lang.T("done.build_text"))
	}
	kb.Row(botkit.Btn(lang.T("btn.bots"), cbBots))
	return sc.Card(purchaseCard(p)...), navHome(kb)
}

func (u *UI) refusedScreen(p creatorv1.Purchase) (*page.Page, *botkit.Kb) {
	kb := botkit.NewKb().Screen("shop_home")
	if insufficient(p.Failure) {
		kb.Screen("refused_funds")
		if b, ok := u.topupBtn(); ok {
			kb.Row(b)
		}
		return page.New("⚠️", lang.T("funds.title")).Text(lang.T("refused.funds_text")), navHome(kb)
	}
	kb.Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop))
	return page.New("⚠️", byKind(p, "refused")).Text(lang.T("refused.text")), navHome(kb)
}

// failedScreen says where the money is: back, or never taken.
func failedScreen(p creatorv1.Purchase) (*page.Page, *botkit.Kb) {
	kb := botkit.NewKb().Screen("shop_home")
	money := lang.T("failed.refunded")
	if p.Free {
		money = lang.T("failed.free")
	}
	sc := page.New("⚠️", byKind(p, "failed")).Text(money).Card(purchaseCard(p)...).Note(lang.T("failed.again"))
	if p.Kind == "renewal" {
		kb.Screen("failed_renew")
	}
	if p.Kind != "renewal" {
		kb.Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop))
	} else if b, ok := idPrimary(lang.T("btn.renew_again"), cbRenew, p.Instance); ok && p.Instance != "" {
		kb.Row(b)
	}
	return sc, navHome(kb)
}

func (u *UI) onStatus(c *botkit.Ctx) error {
	l, err := u.be.Purchases(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	for _, p := range l.Items {
		if p.ID == c.Data {
			return u.showPurchase(c, p)
		}
	}
	return c.EditScreen(page.New("⚠️", lang.T("status.missing")).Text(lang.T("status.missing_text")),
		botkit.NewKb().Screen("status_missing").Row(botkit.Btn(lang.T("btn.purchases"), cbPurchases+"0"), botkit.Home(cbHome)))
}
