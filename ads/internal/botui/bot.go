// Package botui is the advertiser's Telegram front end: menus, wizards and
// confirm screens over the five advertiser subjects of ads/v1 and the wallet
// balance. It holds no state of its own (flows and confirm tokens live in the
// botkit store) and no business rule: the ads service decides, the wallet
// moves money.
package botui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/products/kit/bottoken"
)

// Config is what the UI needs besides the backend.
type Config struct {
	Asset     string // unit campaign prices are in; the service refuses another
	WalletBot string // username of walletbot; empty hides the buttons
	// CreatorBot is creatorbot's username for the cross-bot row; empty hides it.
	CreatorBot string
	// WalletName and CreatorName, when set, give the username as it is now.
	WalletName, CreatorName func() string
	Log                     *slog.Logger
	// Chats resolves @username to a channel. Optional: without it only a
	// forwarded post or a numeric id is accepted.
	Chats ChatResolver
	// Photos downloads the photo of a view ad. Optional: without it a view
	// ad is text only.
	Photos PhotoFetcher
	// Switches is what the platform's operator has turned on or off; nil is
	// every default.
	Switches *pbot.Client
	// Buttons is the operator's arrangement; nil leaves every keyboard as built.
	Buttons *botbuttons.Applier
}

// ChatResolver is tg.Client.GetChat.
type ChatResolver interface {
	GetChat(ctx context.Context, ref string) (tg.Chat, error)
}

// UI holds the handlers.
type UI struct {
	ads Ads
	cfg Config
}

// New builds the UI.
func New(ads Ads, cfg Config) (*UI, error) {
	if ads == nil || strings.TrimSpace(cfg.Asset) == "" {
		return nil, errors.New("botui: backend and asset are required")
	}
	if cfg.WalletBot != "" {
		if _, err := botkit.DeepLink(cfg.WalletBot, "topup"); err != nil {
			return nil, fmt.Errorf("botui: wallet bot username: %w", err)
		}
	}
	if cfg.CreatorBot != "" {
		if _, err := botkit.DeepLink(cfg.CreatorBot, ""); err != nil {
			return nil, fmt.Errorf("botui: creator bot username: %w", err)
		}
	}
	return &UI{ads: ads, cfg: cfg}, nil
}

const (
	pageSize = 5

	flowChat  = "new.chat"
	flowTitle = "new.title"
	flowPrice = "new.price"
	flowFund  = "fund.amount"

	maxTitle = 100
)

type newFlow struct {
	Chat    int64  `json:"chat,omitempty"`
	Title   string `json:"title,omitempty"`
	Suggest string `json:"suggest,omitempty"`
}

type fundFlow struct {
	ID int64 `json:"id"`
}

// Token payloads: what the confirm screen showed, nothing else.
type createPayload struct {
	Chat  int64  `json:"chat"`
	Title string `json:"title"`
	Price int64  `json:"price"`
}

type fundPayload struct {
	ID     int64 `json:"id"`
	Amount int64 `json:"amount"`
}

type pausePayload struct {
	ID   int64  `json:"id"`
	From string `json:"from"` // the state the user saw
}

type deletePayload struct {
	ID             int64 `json:"id"`
	RefundedBefore int64 `json:"rb"`
}

func party(uid int64) string { return "user:" + strconv.FormatInt(uid, 10) }

// Router wires every command, button and step.
func (u *UI) Router() *botkit.Router {
	r := botkit.NewRouter().
		Command("start", u.start).
		Command("menu", u.menu).
		Command("help", u.help).
		Command("cancel", u.cancelCmd).
		Command("new", u.kindChoice).
		Command("campaigns", func(c *botkit.Ctx) error { return u.list(c, 0) }).
		Command("balance", u.balance).
		UnknownCommand(u.menu).
		Callback(pbot.CbJoined, func(c *botkit.Ctx) error { return u.cfg.Switches.Rejoin(c, u.menu) }).
		Callback("menu", u.menu).
		Callback("x", u.cancelBtn).
		Callback("", u.oldButton).
		Callback(botbuttons.Route, u.cfg.Buttons.Handler(u.oldButton)).
		Callback("help", u.help).
		Callback("bal", u.balance).
		Callback("list:", func(c *botkit.Ctx) error { return u.list(c, atoi(c.Data)) }).
		Callback("c:", u.detail).
		Callback("rc:", u.recheck).
		Callback("rp:", u.report).
		Callback("nw", u.kindChoice).
		Callback("nj", u.newStart).
		Callback("nvw", u.viewStart).
		Callback("nb0", u.viewNoButtons).
		Callback("nvok:", u.newViewConfirm).
		Callback(retryView, u.newViewConfirm).
		Callback("nt", u.newTitleSuggested).
		Callback("nok:", u.newConfirm).
		Callback(retryCreate, u.newConfirm).
		Callback("fd:", u.fundAsk).
		Callback("fok:", u.fundConfirm).
		Callback(retryFund, u.fundConfirm).
		Callback("ps:", u.pauseAsk).
		Callback("pok:", u.pauseConfirm).
		Callback(retryPause, u.pauseConfirm).
		Callback("dl:", u.deleteAsk).
		Callback("dok:", u.deleteConfirm).
		Step(u.step).
		Text(u.menu)
	r.Guard(u.cfg.Switches.Guard(Switches))
	return r
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	if n < 0 {
		return 0
	}
	return n
}

func id64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// ── keyboards ──────────────────────────────────────────────────────────────

func btnMenu() tg.InlineKeyboardButton { return botkit.Home("menu") }

func kbHome() *botkit.Kb { return botkit.NewKb().Screen("home").Row(btnMenu()) }

func btnCancel(data string) tg.InlineKeyboardButton { return botkit.Btn(t("ads.btn.cancel"), data) }

func kbCancel() *botkit.Kb { return botkit.NewKb().Screen("cancel").Row(btnCancel("x")) }

func cidStr(id int64) string { return strconv.FormatInt(id, 10) }

// topupBtn is the wallet's top-up link as the page's main (coloured) button.
func (u *UI) topupBtn() []tg.InlineKeyboardButton {
	wallet := u.walletBot()
	if wallet == "" {
		return nil
	}
	l, err := botkit.DeepLink(wallet, "topup")
	if err != nil {
		return nil
	}
	b := botkit.URLBtn(t("ads.btn.topup"), l)
	b.Style = botkit.StylePrimary
	return []tg.InlineKeyboardButton{b}
}

// crossRow is the guide's §9 row: links to the other two bots, fixed names.
func (u *UI) crossRow() []tg.InlineKeyboardButton {
	var row []tg.InlineKeyboardButton
	wallet, creator := u.walletBot(), bottoken.Read(u.cfg.CreatorName, u.cfg.CreatorBot)
	if l, err := botkit.DeepLink(wallet, ""); wallet != "" && err == nil {
		row = append(row, botkit.URLBtn(t("ads.btn.wallet"), l))
	}
	if l, err := botkit.DeepLink(creator, ""); creator != "" && err == nil {
		row = append(row, botkit.URLBtn(t("ads.btn.creator"), l))
	}
	return row
}

func (u *UI) walletBot() string { return bottoken.Read(u.cfg.WalletName, u.cfg.WalletBot) }

// humanText is the message for err. The support code is only shown when the
// failure is an internal one the person cannot act on.
func humanText(c *botkit.Ctx, err error) string {
	text, _ := botkit.Humanize(c.Log, ErrTable(), err)
	if expected(err) {
		if i := strings.Index(text, "\n\n"+botkit.ErrIDLabel); i >= 0 {
			return text[:i]
		}
		return text
	}
	return strings.Replace(text, botkit.ErrIDLabel, t("ads.fail.trace"), 1)
}

// failure is a failed step as a page, without the text's own warning sign.
func failure(title, text string) *page.Page {
	return errPage(title, strings.TrimPrefix(text, "⚠️ "))
}

// fail tells the person what happened through the table, with the button that
// fixes it (or a way back). A read that got no answer changed nothing, so it
// is not told to press a confirm button again.
func (u *UI) fail(c *botkit.Ctx, err error) error {
	kb := u.failKb(err)
	text := humanText(c, err)
	if retryable(err) {
		text = t("ads.fail.down")
	}
	return c.ReplyScreen(failure(t("ads.fail.title"), text), kb)
}

// failKb is the way on from a failure.
func (u *UI) failKb(err error) *botkit.Kb {
	kb := botkit.NewKb().Screen("fail")
	if errorsv1.Reason(err) == "insufficient_funds" {
		kb.Row(u.topupBtn()...)
	}
	return kb.Row(botkit.Btn(t("ads.btn.list"), "list:0"), btnMenu())
}

func notFound() error { return errorsv1.New(errorsv1.CodeNotFound, "campaign not in the user's list") }

// find reads one of the user's campaigns from their own listing; the service
// owns "not yours is not found", so another person's id is simply absent.
func (u *UI) find(c *botkit.Ctx, id int64) (adsv1.Campaign, error) {
	list, err := u.ads.MyCampaigns(c.Context(), party(c.UserID))
	if err != nil {
		return adsv1.Campaign{}, err
	}
	for _, x := range list {
		if x.ID == id {
			return x, nil
		}
	}
	return adsv1.Campaign{}, notFound()
}

func canFund(s string) bool {
	return s == adsv1.StatePending || s == adsv1.StateActive || s == adsv1.StatePaused || s == adsv1.StateExhausted
}

func canPause(s string) bool { return s == adsv1.StateActive || s == adsv1.StatePaused }

func (u *UI) kbCampaign(cm adsv1.Campaign, pre ...[]tg.InlineKeyboardButton) *botkit.Kb {
	s := cidStr(cm.ID)
	kb := botkit.NewKb().Screen("campaign")
	for _, row := range pre {
		kb.Row(row...)
	}
	var row []tg.InlineKeyboardButton
	if canFund(cm.State) && u.open("cb:fd:") {
		row = append(row, botkit.BtnPrimary(t("ads.btn.fund"), "fd:"+s))
	}
	switch cm.State {
	case adsv1.StateActive:
		row = append(row, botkit.Btn(t("ads.btn.pause"), "ps:"+s))
	case adsv1.StatePaused:
		if u.open("cb:fd:") {
			row = append(row, botkit.Btn(t("ads.btn.resume"), "ps:"+s))
		}
	}
	kb.Row(row...)
	var last []tg.InlineKeyboardButton
	if u.open("cb:rp:") {
		last = append(last, botkit.Btn(t("ads.btn.report"), "rp:"+s))
	}
	if canFund(cm.State) {
		last = append(last, botkit.Btn(t("ads.btn.delete"), "dl:"+s))
	}
	return kb.Row(last...).Row(botkit.Back("list:0"), btnMenu())
}

// backKb leads from a refusal back to the campaign.
func backKb(id int64) *botkit.Kb {
	return botkit.NewKb().Screen("back_menu").Row(botkit.Back("c:"+cidStr(id)), btnMenu())
}

// backToCampaign is the "no, go back" row of a confirm screen.
func backToCampaign(id int64) tg.InlineKeyboardButton { return btnCancel("c:" + cidStr(id)) }

// ── /start ─────────────────────────────────────────────────────────────────

// newRow is the "new campaign" button, empty while new campaigns are closed.
func (u *UI) newRow() []tg.InlineKeyboardButton {
	if !u.open("cb:nw") {
		return nil
	}
	return []tg.InlineKeyboardButton{botkit.BtnPrimary(t("ads.btn.new"), "nw")}
}

// start is /start: the menu, or straight to the page a deep link names
// ("c<id>" the campaign, "f<id>" its top-up, "new" the wizard), no extra
// message. The payload is untrusted; every page re-reads the user's own list.
func (u *UI) start(c *botkit.Ctx) error {
	p := strings.TrimSpace(c.Args)
	if p != "" && botkit.ValidPayload(p) {
		switch {
		case strings.HasPrefix(p, "r_"):
			return u.unless(c, "cb:rp:", func(c *botkit.Ctx) error { return u.sharedReport(c, p[2:]) })
		case p == "new":
			return u.unless(c, "cmd:new", u.kindChoice)
		case len(p) > 1 && p[0] == 'c' && allDigits(p[1:]):
			c.Data = p[1:]
			_ = c.ClearFlow()
			return u.detail(c)
		case len(p) > 1 && p[0] == 'f' && allDigits(p[1:]):
			c.Data = p[1:]
			_ = c.ClearFlow()
			return u.unless(c, "cb:fd:", u.fundAsk)
		}
	}
	return u.menu(c)
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// ── my campaigns ───────────────────────────────────────────────────────────

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func (u *UI) list(c *botkit.Ctx, n int) error {
	items, err := u.ads.MyCampaigns(c.Context(), party(c.UserID))
	if err != nil {
		return u.fail(c, err)
	}
	if len(items) == 0 {
		p := page.New("📣", t("ads.list.title")).Text(t("ads.list.empty")).Note(t("ads.list.emptyNext"))
		return show(c, p, botkit.NewKb().Screen("list_empty").Row(u.newRow()...).Row(btnMenu()))
	}
	byUrgency(items)
	pages := (len(items) + pageSize - 1) / pageSize
	if n >= pages {
		n = pages - 1
	}
	chunk := items[n*pageSize : min(len(items), (n+1)*pageSize)]
	p := page.New("📣", t("ads.list.title"))
	kb := botkit.NewKb().Screen("list")
	for _, cm := range chunk {
		p.List(listItem(cm))
		kb.Pack(botkit.Btn(listItem(cm).Mark+" "+truncate(cm.Title, 24), "c:"+cidStr(cm.ID)))
	}
	var nav []tg.InlineKeyboardButton
	if n > 0 {
		nav = append(nav, botkit.Btn(t("ads.btn.prev"), "list:"+strconv.Itoa(n-1)))
	}
	if n < pages-1 {
		nav = append(nav, botkit.Btn(t("ads.btn.next"), "list:"+strconv.Itoa(n+1)))
	}
	if pages > 1 {
		p.Note(t("ads.list.page", v{"page": fa.Int(int64(n + 1)), "pages": fa.Int(int64(pages))}))
	}
	kb.Row(nav...)
	kb.Row(u.newRow()...).Row(btnMenu())
	return show(c, p, kb)
}

// listItem is one campaign in the list: where it stands, then its figures
// once there are any.
func listItem(cm adsv1.Campaign) page.Item {
	it := page.Item{Mark: stateDot(cm.State), Name: cm.Title, Facts: []string{stateWords(cm.State)}}
	if waiting(cm) {
		it.Mark, it.Facts = fa.DotGrace, []string{statusWords(cm)}
	}
	if !started(cm) {
		if left := remaining(cm); left > 0 {
			it.Facts = append(it.Facts, t("ads.list.budget", v{"amount": Format(left, assetOf(cm))}))
		}
		return it
	}
	if cm.Kind == adsv1.KindView {
		it.Facts = append(it.Facts, t("ads.list.views", v{"n": fa.Int(int64(cm.Views))}))
	} else {
		it.Facts = append(it.Facts, t("ads.list.members", v{"joined": fa.Int(int64(cm.Joined)), "inside": fa.Int(int64(cm.Members))}))
	}
	it.Facts = append(it.Facts, t("ads.list.spent", v{"spent": spentOf(cm)}))
	return it
}

func (u *UI) detail(c *botkit.Ctx) error {
	cm, err := u.find(c, id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	return u.page(c, cm, nil)
}

// ── balance ────────────────────────────────────────────────────────────────

func (u *UI) balance(c *botkit.Ctx) error {
	bal, err := u.ads.Balance(c.Context(), party(c.UserID))
	if err != nil {
		return u.fail(c, err)
	}
	rows := []page.Row{page.Strong(t("ads.balance.spendable"), Format(bal.Spendable.Minor(), string(bal.Spendable.Asset())))}
	credit := false
	// The spendable asset is already shown above; only another asset the user
	// actually holds is added. Zero amounts are left out.
	for _, a := range bal.PerAsset {
		if a.Asset() == bal.Spendable.Asset() || a.Minor() == 0 {
			continue
		}
		if string(a.Asset()) == "CREDIT" {
			credit = true
			rows = append(rows, page.KV(t("ads.balance.credit"), Format(a.Minor(), "")))
			continue
		}
		rows = append(rows, page.KV(string(a.Asset()), Format(a.Minor(), string(a.Asset()))))
	}
	p := page.New("💰", t("ads.balance.title")).Card(rows...)
	if credit {
		p.Note(t("ads.balance.creditNote"))
	}
	kb := botkit.NewKb().Screen("balance").Row(u.topupBtn()...).Row(u.crossRow()...).Row(btnMenu())
	return show(c, p, kb)
}

// ── new campaign ───────────────────────────────────────────────────────────

// wizPage is a wizard step's page with its counter.
func wizPage(step int) *page.Page {
	return page.New("➕", t("ads.wiz.title", v{"step": fa.Int(int64(step))}))
}

// retryStep tells what to fix on a step; the conversation stays where it is.
func retryStep(c *botkit.Ctx, html string, kb *botkit.Kb) error {
	return c.ReplyScreen(errPage(t("ads.err.inputTitle"), html), kb)
}

func (u *UI) newStart(c *botkit.Ctx) error {
	if err := c.SetFlow(flowChat, newFlow{}); err != nil {
		return err
	}
	p := wizPage(1).Text(t("ads.wiz.channel")).TextHTML(t("ads.wiz.channelHow")).Note(t("ads.wiz.channelNote"))
	return show(c, p, kbCancel())
}

func normalizeDigits(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= '۰' && r <= '۹':
			b.WriteRune('0' + (r - '۰'))
		case r >= '٠' && r <= '٩':
			b.WriteRune('0' + (r - '٠'))
		case r == ' ' || r == '‌' || r == '‎' || r == '‏':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// parseChatID reads a typed channel id: a non-zero integer. Channels and
// supergroups are negative; a positive id is a person, not a channel.
func parseChatID(s string) (int64, bool) {
	n, err := strconv.ParseInt(normalizeDigits(s), 10, 64)
	if err != nil || n >= 0 {
		return 0, false
	}
	return n, true
}

func (u *UI) step(c *botkit.Ctx, f botkit.Flow) error {
	switch f.Name {
	case flowChat:
		return u.gotChat(c)
	case flowTitle:
		return u.gotTitle(c, f)
	case flowPrice:
		return u.gotPrice(c, f)
	case flowViewTitle:
		return u.gotViewTitle(c, f)
	case flowViewCreative:
		return u.gotViewCreative(c, f)
	case flowViewButtons:
		return u.gotViewButtons(c, f)
	case flowViewPrice:
		return u.gotViewPrice(c, f)
	case flowFund:
		return u.gotFundAmount(c, f)
	}
	return c.ClearFlow()
}

// usernameRef extracts a public channel name from "@name", "name" or a
// t.me/name link. Invite links (t.me/+…, joinchat) cannot be resolved.
func usernameRef(s string) (string, bool) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, p := range []string{"https://t.me/", "http://t.me/", "t.me/", "@"} {
		if strings.HasPrefix(low, p) {
			s = s[len(p):]
			break
		}
	}
	if len(s) < 4 || len(s) > 32 {
		return "", false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return "", false
		}
	}
	return s, true
}

func (u *UI) gotChat(c *botkit.Ctx) error {
	m := c.Message
	var d newFlow
	switch {
	case m.ForwardFromChat != nil:
		if m.ForwardFromChat.Type != "channel" || m.ForwardFromChat.ID == 0 {
			return retryStep(c, t("ads.err.notChannel"), kbCancel())
		}
		d.Chat, d.Suggest = m.ForwardFromChat.ID, strings.TrimSpace(m.ForwardFromChat.Title)
	default:
		if id, ok := parseChatID(m.Text); ok {
			d.Chat = id
			break
		}
		if _, err := strconv.ParseInt(normalizeDigits(m.Text), 10, 64); err == nil {
			return retryStep(c, t("ads.err.positive"), kbCancel())
		}
		name, ok := usernameRef(m.Text)
		if !ok {
			return retryStep(c, t("ads.err.badRef"), kbCancel())
		}
		if u.cfg.Chats == nil {
			return retryStep(c, t("ads.err.cantResolve"), kbCancel())
		}
		chat, err := u.cfg.Chats.GetChat(c.Context(), "@"+name)
		if err != nil || chat.ID == 0 || (chat.Type != "channel" && chat.Type != "supergroup") {
			return retryStep(c, t("ads.err.noChat"), kbCancel())
		}
		d.Chat, d.Suggest = chat.ID, strings.TrimSpace(chat.Title)
	}
	return u.afterChat(c, d)
}

func (u *UI) afterChat(c *botkit.Ctx, d newFlow) error {
	if err := c.SetFlow(flowTitle, d); err != nil {
		return err
	}
	kb := botkit.NewKb().Screen("use_name")
	p := wizPage(2)
	if d.Suggest != "" && utf8.RuneCountInString(d.Suggest) <= maxTitle {
		p.TextHTML(t("ads.wiz.found", v{"name": botkit.Esc(d.Suggest)})).Text(t("ads.wiz.foundAsk"))
		kb.Row(botkit.BtnPrimary(t("ads.btn.useName"), "nt"))
	} else {
		p.Text(t("ads.wiz.name")).Note(t("ads.wiz.nameHow"))
	}
	return c.ReplyScreen(p, kb.Row(btnCancel("x")))
}

// askPrice is the last step. Nobody gives a join link: the member bot makes
// one, so that every join can be counted.
func (u *UI) askPrice(c *botkit.Ctx, d newFlow) error {
	if err := c.SetFlow(flowPrice, d); err != nil {
		return err
	}
	p := wizPage(3).Text(t("ads.wiz.price", v{"asset": u.cfg.Asset})).TextHTML(t("ads.wiz.example")).
		Text(t("ads.wiz.priceNote")).Note(t("ads.wiz.linkNote"))
	return show(c, p, kbCancel())
}

func (u *UI) newTitleSuggested(c *botkit.Ctx) error {
	f, err := c.Flow()
	if err != nil {
		return err
	}
	if f.Name != flowTitle {
		return botkit.ErrExpired
	}
	var d newFlow
	if err := f.Decode(&d); err != nil || d.Suggest == "" {
		return botkit.ErrExpired
	}
	d.Title = d.Suggest
	return u.askPrice(c, d)
}

func (u *UI) gotTitle(c *botkit.Ctx, f botkit.Flow) error {
	var d newFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	name := strings.TrimSpace(c.Text())
	if name == "" || utf8.RuneCountInString(name) > maxTitle {
		return retryStep(c, t("ads.err.title"), kbCancel())
	}
	d.Title = name
	return u.askPrice(c, d)
}

// amountHint says only what to fix in a typed amount.
func amountHint(key string, err error) string {
	if errors.Is(err, ErrAmountSeparator) {
		return t(key + "Sep")
	}
	return t(key)
}

func (u *UI) gotPrice(c *botkit.Ctx, f botkit.Flow) error {
	var d newFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	minor, err := ParseAmount(c.Text(), u.cfg.Asset)
	if err != nil {
		return retryStep(c, amountHint("ads.err.price", err), kbCancel())
	}
	data, err := c.IssueToken("nok:", "campaign.create", createPayload{Chat: d.Chat, Title: d.Title, Price: minor})
	if err != nil {
		return err
	}
	if err := c.ClearFlow(); err != nil {
		return err
	}
	rows := []page.Row{page.KV(t("ads.sum.name"), d.Title)}
	if d.Suggest != "" && d.Suggest != d.Title {
		rows = append(rows, page.KV(t("ads.sum.channel"), d.Suggest))
	}
	rows = append(rows,
		page.Code(t("ads.sum.channelId"), strconv.FormatInt(d.Chat, 10)),
		page.Strong(t("ads.card.price"), Format(minor, u.cfg.Asset)),
		page.KV(t("ads.sum.link"), t("ads.sum.linkAuto")))
	p := page.New("✅", t("ads.sum.title")).Card(rows...).Text(t("ads.sum.free")).Note(t("ads.sum.after"))
	return c.ReplyScreen(p, botkit.NewKb().Screen("submit").Row(botkit.BtnSuccess(t("ads.btn.submit"), data), btnCancel("x")))
}

// redeem consumes the confirm button's token; a stranger's press or a stale
// button is answered by the framework's "expired" message.
func redeem(c *botkit.Ctx, v any) (botkit.Redemption, error) {
	red, err := c.RedeemToken()
	if err != nil {
		return red, err
	}
	if err := red.Decode(v); err != nil {
		return red, botkit.ErrExpired
	}
	return red, nil
}

// working is the instant toast on a confirm button, before the command runs.
func working(c *botkit.Ctx) { _ = c.Answer(t("ads.toast.working"), false) }

// outcome handles a failed command: when its fate is unknown the token goes
// back so the same button, with the same key, can be pressed again.
func (u *UI) outcome(c *botkit.Ctx, red botkit.Redemption, err error) error {
	if retryable(err) {
		p := failure(t("ads.fail.unknownTitle"), humanText(c, err))
		if rerr := c.Bot.Tokens().Restore(c.Context(), red); rerr != nil {
			c.Log.Error("could not restore the confirm token", "err", rerr)
			return c.ReplyScreen(p, nil)
		}
		var kb *botkit.Kb
		if data := retryData(c, red.Token); data != "" {
			kb = botkit.NewKb().Screen("ask_again").Row(botkit.BtnPrimary(pbot.TextAgain, data)).Row(btnMenu())
		}
		return c.ReplyScreen(p, kb)
	}
	return u.fail(c, err)
}

// created is the answer to a registered campaign of either kind.
func (u *UI) created(c *botkit.Ctx, cm adsv1.Campaign) error {
	p := page.New("✅", t("ads.done.created")).Text(t("ads.done.createdBody"))
	return c.ReplyScreen(campaignBody(p, cm, true), u.kbCampaign(cm))
}

func (u *UI) newConfirm(c *botkit.Ctx) error {
	var p createPayload
	red, err := redeem(c, &p)
	if err != nil {
		return err
	}
	working(c)
	cm, err := u.ads.Create(c.Context(), adsv1.CreateCampaign{
		User: party(c.UserID), ChatID: p.Chat, Title: p.Title,
		PricePer100: adsv1.Money{Asset: u.cfg.Asset, Minor: p.Price}, Key: red.Key,
	})
	if err != nil {
		return u.outcome(c, red, err)
	}
	return u.created(c, cm)
}

// ── fund ───────────────────────────────────────────────────────────────────

func (u *UI) fundAsk(c *botkit.Ctx) error {
	cm, err := u.find(c, id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	if !canFund(cm.State) {
		return show(c, errPage(t("ads.fund.closed"), t("ads.fund.closedBody", v{"state": stateWords(cm.State)})), backKb(cm.ID))
	}
	if err := c.SetFlow(flowFund, fundFlow{ID: cm.ID}); err != nil {
		return err
	}
	p := page.New("💳", t("ads.fund.title")).
		Card(page.KV(t("ads.card.campaign"), cm.Title), page.Strong(t("ads.fund.now"), Format(cm.Budget.Minor, assetOf(cm)))).
		TextHTML(t("ads.fund.ask", v{"asset": assetOf(cm)})).
		Note(t("ads.fund.note"))
	return show(c, p, botkit.NewKb().Screen("cancel").Row(backToCampaign(cm.ID)))
}

// shortPage says by how much the wallet falls short.
func shortPage(need, have int64, asset string) *page.Page {
	return page.New("⚠️", t("ads.short.title")).Text(t("ads.short.untouched")).
		Card(page.KV(t("ads.short.need"), Format(need, asset)),
			page.KV(t("ads.short.have"), Format(have, asset)),
			page.Strong(t("ads.short.missing"), Format(need-have, asset))).
		Note(t("ads.short.note"))
}

func (u *UI) topupScreen(c *botkit.Ctx, cm adsv1.Campaign, need int64, have int64) error {
	return c.ReplyScreen(shortPage(need, have, assetOf(cm)), botkit.NewKb().Screen("short").Row(u.topupBtn()...).Row(botkit.Back("c:"+cidStr(cm.ID)), btnMenu()))
}

func (u *UI) gotFundAmount(c *botkit.Ctx, f botkit.Flow) error {
	var d fundFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	cm, err := u.find(c, d.ID)
	if err != nil {
		_ = c.ClearFlow()
		return u.fail(c, err)
	}
	if !canFund(cm.State) {
		_ = c.ClearFlow()
		return c.ReplyScreen(errPage(t("ads.fund.closed"), t("ads.fund.closedBody", v{"state": stateWords(cm.State)})), backKb(cm.ID))
	}
	minor, err := ParseAmount(c.Text(), cm.Budget.Asset)
	if err != nil {
		return retryStep(c, amountHint("ads.err.amount", err), botkit.NewKb().Screen("cancel").Row(backToCampaign(cm.ID)))
	}
	bal, err := u.ads.Balance(c.Context(), party(c.UserID))
	if err != nil {
		return u.fail(c, err)
	}
	have := bal.Spendable.Minor()
	same := string(bal.Spendable.Asset()) == cm.Budget.Asset
	if same && minor > have {
		return u.topupScreen(c, cm, minor, have)
	}
	data, err := c.IssueToken("fok:", "campaign.fund", fundPayload{ID: cm.ID, Amount: minor})
	if err != nil {
		return err
	}
	if err := c.ClearFlow(); err != nil {
		return err
	}
	wallet := Format(have, string(bal.Spendable.Asset()))
	if same {
		wallet += " ← <b>" + Format(have-minor, cm.Budget.Asset) + "</b>"
	}
	p := page.New("✅", t("ads.fund.confirm")).
		Card(page.KV(t("ads.card.campaign"), cm.Title),
			page.Strong(t("ads.fund.amount"), Format(minor, cm.Budget.Asset)),
			page.KVHTML(t("ads.fund.budget"), Format(cm.Budget.Minor, cm.Budget.Asset)+" ← <b>"+Format(cm.Budget.Minor+minor, cm.Budget.Asset)+"</b>"),
			page.KVHTML(t("ads.fund.wallet"), wallet)).
		Text(t("ads.fund.warn"))
	yes := botkit.BtnSuccess(t("ads.btn.pay", v{"amount": Format(minor, cm.Budget.Asset)}), data)
	return c.ReplyScreen(p, botkit.NewKb().Screen("confirm_fund").Row(yes).Row(backToCampaign(cm.ID)))
}

func (u *UI) fundConfirm(c *botkit.Ctx) error {
	var p fundPayload
	red, err := redeem(c, &p)
	if err != nil {
		return err
	}
	working(c)
	cm, err := u.ads.Fund(c.Context(), adsv1.FundCampaign{
		User: party(c.UserID), ID: p.ID, Amount: adsv1.Money{Asset: u.cfg.Asset, Minor: p.Amount}, Key: red.Key,
	})
	if err != nil {
		if errorsv1.Reason(err) == "insufficient_funds" {
			p := page.New("⚠️", t("ads.short.title")).Text(t("ads.short.untouched")).Note(t("ads.short.note"))
			return c.ReplyScreen(p, botkit.NewKb().Screen("short_menu").Row(u.topupBtn()...).Row(btnMenu()))
		}
		return u.outcome(c, red, err)
	}
	done := page.New("✅", t("ads.done.funded")).TextHTML(t("ads.done.fundedBody", v{"amount": Format(p.Amount, cm.Budget.Asset)}))
	return c.ReplyScreen(campaignBody(done, cm, true), u.kbCampaign(cm))
}

// ── pause / resume ─────────────────────────────────────────────────────────

func (u *UI) pauseAsk(c *botkit.Ctx) error {
	cm, err := u.find(c, id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	if !canPause(cm.State) {
		return c.EditScreen(errPage(t("ads.pause.closed"), t("ads.pause.closedBody", v{"state": stateWords(cm.State)})), backKb(cm.ID))
	}
	if cm.State == adsv1.StatePaused {
		if walled, err := u.cfg.Switches.Wall(c, Switches, "cb:fd:"); walled || err != nil {
			return err
		}
		if closed := u.closed("cb:fd:"); closed != "" {
			return c.Answer(closed, true)
		}
	}
	data, err := c.IssueToken("pok:", "campaign.pause", pausePayload{ID: cm.ID, From: cm.State})
	if err != nil {
		return err
	}
	var p *page.Page
	var yes string
	if cm.State == adsv1.StateActive {
		p = page.New("⏸", t("ads.pause.title")).Text(t("ads.pause.body", v{"title": cm.Title}))
		yes = t("ads.btn.doPause")
	} else {
		p = page.New("▶️", t("ads.pause.resumeTitle")).Text(t("ads.pause.resumeBody", v{"title": cm.Title})).
			Card(page.Strong(t("ads.pause.left"), Format(remaining(cm), assetOf(cm))))
		yes = t("ads.btn.doResume")
	}
	return c.EditScreen(p, botkit.NewKb().Screen("confirm_pause").Row(botkit.BtnPrimary(yes, data)).Row(backToCampaign(cm.ID)))
}

func (u *UI) pauseConfirm(c *botkit.Ctx) error {
	var p pausePayload
	red, err := redeem(c, &p)
	if err != nil {
		return err
	}
	// Resuming spends again, so the funding switch closes it; a retry of a
	// press that was already accepted does not ask again.
	if p.From == adsv1.StatePaused && !strings.HasPrefix(c.Callback.Data, retryPause) {
		if walled, err := u.cfg.Switches.Wall(c, Switches, "cb:fd:"); walled || err != nil {
			return err
		}
		if closed := u.closed("cb:fd:"); closed != "" {
			return c.Answer(closed, true)
		}
	}
	working(c)
	// The subject is a toggle without a key, so a retry after a lost answer
	// could flip it back. Act only if the campaign is still in the state the
	// person saw; otherwise report what it is now and do nothing.
	cur, err := u.find(c, p.ID)
	if err != nil {
		return u.fail(c, err)
	}
	if cur.State != p.From {
		changed := page.New("⚠️", t("ads.done.changed")).Text(t("ads.done.changedBody"))
		return c.EditScreen(campaignBody(changed, cur, true), u.kbCampaign(cur))
	}
	out, err := u.ads.Pause(c.Context(), adsv1.CampaignAction{User: party(c.UserID), ID: p.ID})
	if err != nil {
		return u.outcome(c, red, err)
	}
	return c.EditScreen(campaignBody(toggled(p.From, out.State), out, true), u.kbCampaign(out))
}

// toggled heads the page after a pause or a resume.
func toggled(from, now string) *page.Page {
	switch {
	case from != adsv1.StatePaused:
		return page.New("✅", t("ads.done.paused"))
	case now == adsv1.StateExhausted:
		return page.New("⚠️", t("ads.done.resumedEmpty")).Text(t("ads.done.resumedEmptyBody"))
	}
	return page.New("✅", t("ads.done.resumed"))
}

// ── delete ─────────────────────────────────────────────────────────────────

func (u *UI) deleteAsk(c *botkit.Ctx) error {
	cm, err := u.find(c, id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	if !canFund(cm.State) {
		return c.EditScreen(errPage(t("ads.delete.closed"), t("ads.delete.closedBody", v{"state": stateWords(cm.State)})), backKb(cm.ID))
	}
	data, err := c.IssueToken("dok:", "campaign.delete", deletePayload{ID: cm.ID, RefundedBefore: cm.Refunded.Minor})
	if err != nil {
		return err
	}
	p, yes := deletePage(cm)
	return c.EditScreen(p, botkit.NewKb().Screen("confirm_delete").Row(botkit.BtnDanger(yes, data)).Row(backToCampaign(cm.ID)))
}

// deletePage says what deleting returns and what it cannot; yes is the
// confirm button's words, with the amount returning when there is one.
func deletePage(cm adsv1.Campaign) (p *page.Page, yes string) {
	back := remaining(cm)
	p = page.New("🗑", t("ads.delete.title")).Text(t("ads.delete.body", v{"title": cm.Title}))
	yes = t("ads.btn.delete")
	if back > 0 {
		p.TextHTML(t("ads.delete.back", v{"amount": Format(back, assetOf(cm))}))
		yes = t("ads.btn.deleteRefund", v{"amount": Format(back, assetOf(cm))})
	} else {
		p.Text(t("ads.delete.nothing"))
	}
	if cm.Spent.Minor > 0 {
		p.Text(t("ads.delete.spent", v{"amount": Format(cm.Spent.Minor, assetOf(cm))}))
	}
	return p.Warn(t("ads.delete.warn")), yes
}

func (u *UI) deleteConfirm(c *botkit.Ctx) error {
	var p deletePayload
	red, err := redeem(c, &p)
	if err != nil {
		return err
	}
	working(c)
	out, err := u.ads.Delete(c.Context(), adsv1.CampaignAction{User: party(c.UserID), ID: p.ID})
	if err != nil {
		return u.outcome(c, red, err)
	}
	got := out.Refunded.Minor - p.RefundedBefore
	body := t("ads.done.nothing")
	if got > 0 {
		body = t("ads.done.returned", v{"amount": Format(got, u.cfg.Asset)})
	}
	done := page.New("🗑", t("ads.done.deleted")).Text(body)
	return c.ReplyScreen(done, botkit.NewKb().Screen("deleted").Row(botkit.Btn(t("ads.btn.list"), "list:0")).Row(u.crossRow()...).Row(btnMenu()))
}
