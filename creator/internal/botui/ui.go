package botui

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/creator/internal/lang"
)

// Config builds the UI.
type Config struct {
	Backend Backend
	Tokens  TokenChecker

	// SealSecret keys the encryption of a rented bot's token while it waits
	// for the confirm button (CREATORBOT_SEAL_SECRET, this bot's own secret; see seal.go).
	SealSecret string

	// PanelURL is the web panel's public base (https://panel.example). Empty
	// hides the panel buttons. WalletBot is walletbot's username; empty hides
	// the top-up and wallet deep links.
	PanelURL  string
	PanelAuth *redisx.Client
	WalletBot string
	// AdsBot is adsbot's username for the cross-bot link row; empty hides it.
	AdsBot string
	// WalletName and AdsName, when set, give the username as it is now.
	WalletName, AdsName func() string
	// AutoRenewActive says whether creatord really renews by itself. While it
	// does not, the bot never says it will (creator/REVIEW.md 3.1).
	AutoRenewActive bool
	// Switches is what the platform's operator has turned on or off; nil is
	// every default.
	Switches *pbot.Client
	// Buttons is the operator's arrangement; nil leaves every keyboard as built.
	Buttons *botbuttons.Applier

	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// UI is the bot's behaviour. Build the router with Router and give it, with
// ErrTable, to botkit.New.
type UI struct {
	be         Backend
	tokens     TokenChecker
	seal       *sealer
	panelURL   string
	panelAuth  *redisx.Client
	walletBot  string
	adsBot     string
	walletName func() string
	adsName    func() string
	autoRenew  bool
	switches   *pbot.Client
	buttons    *botbuttons.Applier
	now        func() time.Time
}

// New validates the config.
func New(cfg Config) (*UI, error) {
	if cfg.Backend == nil || cfg.Tokens == nil {
		return nil, errors.New("botui: Backend and Tokens are required")
	}
	s, err := newSealer(cfg.SealSecret)
	if err != nil {
		return nil, err
	}
	if cfg.PanelURL != "" {
		pu, err := url.Parse(cfg.PanelURL)
		if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
			return nil, errors.New("botui: PanelURL must be an http(s) URL")
		}
	}
	u := &UI{panelAuth: cfg.PanelAuth, be: cfg.Backend, tokens: cfg.Tokens, seal: s,
		panelURL: strings.TrimRight(cfg.PanelURL, "/"), walletBot: strings.TrimPrefix(cfg.WalletBot, "@"),
		adsBot: strings.TrimPrefix(cfg.AdsBot, "@"), autoRenew: cfg.AutoRenewActive, walletName: cfg.WalletName, adsName: cfg.AdsName, switches: cfg.Switches, buttons: cfg.Buttons, now: cfg.Now}
	if u.now == nil {
		u.now = time.Now
	}
	return u, nil
}

// ErrTable is the Humanize table for every refusal the daemons can return.
func (u *UI) ErrTable() botkit.ErrTable { return errTable() }

// Callback prefixes. Ids that come after them are only ever looked up, with the
// sender's own user id; none of them is an authority.
const (
	cbHome       = "m:"
	cbShop       = "sh:"
	cbProduct    = "pr:"
	cbPlan       = "pl:"
	cbBuy        = "bu:"
	cbBuyOK      = "ok:"
	cbStatus     = "st:"
	cbBots       = "ib:"
	cbBot        = "in:"
	cbRenew      = "rn:"
	cbRenewOK    = "rk:"
	cbCancel     = "ca:"
	cbCancelOK   = "cx:"
	cbResume     = "rs:"
	cbResumeOK   = "rx:"
	cbPanelEnter = "pe:"
	cbPurchases  = "pu:"
	cbWallet     = "wl:"
	cbNoop       = botkit.CopyNoop
)

// staleText is what an old button from a previous message answers.
func staleText() string { return lang.T("stale") }

// Messages are botkit's two bot-level texts, in the guide's words.
func (u *UI) Messages() botkit.Messages {
	return botkit.Messages{Expired: staleText(), Slow: lang.T("slow")}
}

// Commands are the bot's own commands for setMyCommands, beyond start, help, and cancel.
func (u *UI) Commands() []tg.BotCommand {
	if u.panelAuth == nil {
		return nil
	}
	return []tg.BotCommand{
		{Command: "panel_login", Description: lang.T("command.panel_login")},
		{Command: "panel_password", Description: lang.T("command.panel_password")},
	}
}

// Router wires every command and button.
func (u *UI) Router() *botkit.Router {
	r := botkit.NewRouter().
		Command("start", u.safe(u.start)).
		Command("panel_login", u.safe(u.panelLogin)).
		Command("panel_password", u.safe(u.panelPassword)).
		Command("menu", u.safe(u.onHome)).
		Command("help", u.safe(u.help)).
		Command("cancel", u.safe(u.cancel)).
		Callback(cbHome, u.safe(u.onHome)).
		Callback(cbShop, u.safe(u.onShop)).
		Callback(cbProduct, u.safe(u.onProduct)).
		Callback(cbPlan, u.safe(u.onPlan)).
		Callback(cbBuy, u.safe(u.onBuy)).
		Callback(cbBuyOK, u.safe(u.onBuyOK)).
		Callback(retryBuy, u.safe(u.onBuyOK)).
		Callback(cbStatus, u.safe(u.onStatus)).
		Callback(cbBots, u.safe(u.onBots)).
		Callback(cbBot, u.safe(u.onBot)).
		Callback(cbRenew, u.safe(u.onRenew)).
		Callback(cbRenewOK, u.safe(u.onRenewOK)).
		Callback(retryRenew, u.safe(u.onRenewOK)).
		Callback(cbCancel, u.safe(u.onCancel)).
		Callback(cbCancelOK, u.safe(u.onCancelOK)).
		Callback(cbResume, u.safe(u.onResume)).
		Callback(cbResumeOK, u.safe(u.onResumeOK)).
		Callback(cbPanelEnter, u.safe(u.onPanelEnter)).
		Callback(cbPurchases, u.safe(u.onPurchases)).
		Callback(cbWallet, u.safe(u.onWallet)).
		Callback(cbPackages, u.safe(u.onPackages)).
		Callback(cbNoop, func(*botkit.Ctx) error { return nil }).
		Callback(pbot.CbJoined, func(c *botkit.Ctx) error { return u.switches.Rejoin(c, u.safe(u.onHome)) }).
		Callback(botbuttons.Route, u.safe(u.buttons.Handler(u.onStale))).
		Callback("", u.safe(u.onStale)). // longest prefix wins; "" catches every old button
		Step(u.safeStep(u.step)).
		Text(u.safe(u.onText))
	r.Guard(u.guard())
	return r
}

// safe shows a refusal the way the guide asks: what happened, what to do, and
// a button, as its own message. Expired/foreign confirm buttons keep botkit's
// toast; a blocked user is not an error worth a message.
func (u *UI) safe(h botkit.Handler) botkit.Handler {
	return func(c *botkit.Ctx) error { return u.shield(c, h(c)) }
}

func (u *UI) safeStep(h botkit.StepHandler) botkit.StepHandler {
	return func(c *botkit.Ctx, f botkit.Flow) error { return u.shield(c, h(c, f)) }
}

func (u *UI) shield(c *botkit.Ctx, err error) error {
	var ae *tg.APIError
	switch {
	case err == nil,
		errors.Is(err, botkit.ErrExpired), errors.Is(err, botkit.ErrWrongUser),
		errors.Is(err, context.Canceled),
		errors.As(err, &ae) && ae.IsBlocked():
		return err
	}
	sc := errPage(u.humanize(c, err))
	_ = c.Answer("", false)
	return c.ReplyScreen(sc, botkit.NewKb().Screen("nav").Row(botkit.Home(cbHome)))
}

// ── helpers ────────────────────────────────────────────────────────────────

// errPage is an error of the table as a screen: its first line is the title.
func errPage(text string) *page.Page {
	head, rest, _ := strings.Cut(text, "\n")
	p := page.New("⚠️", strings.TrimPrefix(head, "⚠️ "))
	if rest = strings.TrimSpace(rest); rest != "" {
		p.TextHTML(rest)
	}
	return p
}

// show is navigation: edit the pressed message, or reply to a typed command.
func show(c *botkit.Ctx, sc *page.Page, kb *botkit.Kb) error {
	if c.Callback != nil {
		return c.EditScreen(sc, kb)
	}
	return c.ReplyScreen(sc, kb)
}

// idBtn is a callback button carrying an id. An id too long for Telegram's 64
// bytes yields no button; callers say so rather than offering a dead one.
func idBtn(text, prefix, id string) (tg.InlineKeyboardButton, bool) {
	d, err := botkit.Data(prefix, id)
	if err != nil {
		return tg.InlineKeyboardButton{}, false
	}
	return botkit.Btn(text, d), true
}

// idPrimary is idBtn with the screen's one coloured button.
func idPrimary(text, prefix, id string) (tg.InlineKeyboardButton, bool) {
	b, ok := idBtn(text, prefix, id)
	b.Style = botkit.StylePrimary
	return b, ok
}

func (u *UI) panelBtn(text, route string) (tg.InlineKeyboardButton, bool) {
	if u.panelURL == "" {
		return tg.InlineKeyboardButton{}, false
	}
	return botkit.URLBtn(text, u.panelURL+"/#"+route), true
}

// topupBtn is the wallet top-up link, the screen's coloured button wherever it
// is the way forward.
func (u *UI) topupBtn() (tg.InlineKeyboardButton, bool) {
	l, ok := u.botLink(bottoken.Read(u.walletName, u.walletBot), "topup")
	if !ok {
		return tg.InlineKeyboardButton{}, false
	}
	b := botkit.URLBtn(lang.T("btn.topup"), l)
	b.Style = botkit.StylePrimary
	return b, true
}

func (u *UI) walletBtn(text string) (tg.InlineKeyboardButton, bool) {
	l, ok := u.botLink(bottoken.Read(u.walletName, u.walletBot), "")
	if !ok {
		return tg.InlineKeyboardButton{}, false
	}
	return botkit.URLBtn(text, l), true
}

func (u *UI) botLink(username, payload string) (string, bool) {
	if username == "" {
		return "", false
	}
	l, err := botkit.DeepLink(username, payload)
	return l, err == nil
}

// otherBots is the guide's last row on the main menu: the two other bots, by
// their fixed names. A missing username hides its button.
func (u *UI) otherBots(kb *botkit.Kb) {
	var row []tg.InlineKeyboardButton
	if b, ok := u.walletBtn(lang.T("btn.wallet")); ok {
		row = append(row, b)
	}
	if l, ok := u.botLink(bottoken.Read(u.adsName, u.adsBot), ""); ok {
		row = append(row, botkit.URLBtn(lang.T("btn.ads"), l))
	}
	kb.Row(row...)
}

// hereKb is the nav-last row of a screen that is not the menu.
func navHome(kb *botkit.Kb) *botkit.Kb { return kb.Row(botkit.Home(cbHome)) }

func isNotFound(err error) bool { return errorsv1.CodeOf(err) == errorsv1.CodeNotFound }

// unsure reports an error after which a command may or may not have run (or
// certainly did not): the same key is safe to send again, so the confirm token
// is given back and the user presses the same button.
func unsure(err error) bool {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeDeadlineExceeded, errorsv1.CodeUnavailable, errorsv1.CodeConflict, errorsv1.CodeResourceExhausted:
		return true
	}
	return false
}

// ── start, help, cancel, home ──────────────────────────────────────────────

func (u *UI) start(c *botkit.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	sender := c.Sender()
	err := u.be.RecordStart(ctx, UserRef(c.UserID), creatorv1.TelegramProfile{
		FirstName: sender.FirstName, LastName: sender.LastName, Username: sender.Username})
	cancel()
	if err != nil {
		c.Log.Warn("creator bot start was not recorded", "err", err)
	}
	p := strings.TrimSpace(c.Args)
	if p != "" && botkit.ValidPayload(p) {
		// A payload is where a link came from, never an order: it can only
		// take the user to a screen they could open themselves.
		switch {
		case p == "panel_login":
			return u.unless(c, "cmd:panel_login", u.panelLogin)
		case p == "panel_password":
			return u.unless(c, "cmd:panel_password", u.panelPassword)
		case p == "packages":
			return u.unless(c, "cb:"+cbPackages, u.onPackages)
		case strings.HasPrefix(p, "buy_") && len(p) > 4:
			return u.unless(c, "cb:"+cbBuy, func(c *botkit.Ctx) error { return u.openPlan(c, p[4:]) })
		case strings.HasPrefix(p, "bot_") && len(p) > 4:
			if isPublicID(p[4:]) { // the bot's public uuid, as the panel links it
				return u.openBotByPublicID(c, p[4:])
			}
			return u.openBot(c, "inst:"+p[4:])
		}
	}
	return u.home(c, "")
}

func (u *UI) onHome(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return u.home(c, "")
}

func (u *UI) cancel(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return u.home(c, lang.T("home.cancelled"))
}

// home is the menu. It says where the person stands, not what the bot is;
// when creator cannot be asked it shows no state rather than a false zero.
func (u *UI) home(c *botkit.Ctx, note string) error {
	sc := page.New("🏠", lang.T("home.title"))
	if note != "" {
		sc.Text(note)
	}
	care := false
	if l, err := u.be.Instances(c.Context(), UserRef(c.UserID)); err == nil {
		care = u.homeState(sc, l.Items)
	}
	return show(c, sc, u.homeKeys(c, care))
}

// homeState puts the person's bots on the menu; it reports whether one of
// them needs them.
func (u *UI) homeState(sc *page.Page, items []creatorv1.Instance) bool {
	if len(items) == 0 {
		sc.Text(lang.T("home.what"))
		if u.open("cb:" + cbShop) {
			sc.Note(lang.T("home.start"))
		}
		return false
	}
	now := u.now()
	rows := []page.Row{page.KV(lang.T("label.my_bots"), lang.T("value.count", lang.V{"count": len(items)}))}
	urgent, waiting := urgentBot(items, now)
	if waiting == 0 {
		if next, ok := nextEnding(items, now); ok {
			rows = append(rows, page.Strong(lang.T("label.next_end"),
				lang.T("value.next_end", lang.V{"name": shortName(next), "left": leftText(next, now)})))
		}
		sc.Card(rows...)
		return false
	}
	key, v := "home.care", lang.V{"name": shortName(urgent), "state": stateLine(urgent, now)}
	if waiting > 1 {
		key, v["count"] = "home.care_more", waiting-1
	}
	sc.Card(rows...).Warn(lang.T(key, v))
	return true
}

// urgentBot is the bot that needs its owner soonest (grace, then ending, then
// broken, then ended) and how many need them.
func urgentBot(items []creatorv1.Instance, now time.Time) (creatorv1.Instance, int) {
	rank := func(i creatorv1.Instance) int {
		switch ph, _ := termOf(i, now); ph {
		case phaseGrace:
			return 0
		case phaseSoon:
			return 1
		case phaseExpired:
			return 3
		}
		return 2
	}
	var waiting []creatorv1.Instance
	for _, i := range items {
		if needsCare(i, now) {
			waiting = append(waiting, i)
		}
	}
	if len(waiting) == 0 {
		return creatorv1.Instance{}, 0
	}
	return slices.MinFunc(waiting, func(a, b creatorv1.Instance) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return a.ExpiresAt.Compare(b.ExpiresAt)
	}), len(waiting)
}

// nextEnding is the bot whose term ends first; false when none has an end.
func nextEnding(items []creatorv1.Instance, now time.Time) (best creatorv1.Instance, ok bool) {
	for _, i := range items {
		if hasDate(i.ExpiresAt) && now.Before(i.ExpiresAt) && (!ok || i.ExpiresAt.Before(best.ExpiresAt)) {
			best, ok = i, true
		}
	}
	return best, ok
}

// homeKeys colours the shop, or the person's bots when one needs them.
func (u *UI) homeKeys(c *botkit.Ctx, care bool) *botkit.Kb {
	shop := botkit.Btn(lang.T("btn.shop"), cbShop)
	bots := botkit.Btn(lang.T("btn.bots"), cbBots)
	if care {
		bots.Style = botkit.StylePrimary
	} else {
		shop.Style = botkit.StylePrimary
	}
	first := []tg.InlineKeyboardButton{bots}
	if u.open("cb:" + cbShop) {
		first = []tg.InlineKeyboardButton{shop, bots}
	}
	kb := botkit.NewKb().Screen("home").
		Row(first...).
		Row(botkit.Btn(lang.T("btn.purchases"), cbPurchases+"0"), botkit.Btn(lang.T("btn.balance"), cbWallet))
	if b, ok := u.packageBtn(c); ok {
		kb.Row(b)
	}
	u.otherBots(kb)
	return kb
}

func (u *UI) help(c *botkit.Ctx) error {
	kb := botkit.NewKb().Screen("help").Row(botkit.Btn(lang.T("btn.shop"), cbShop), botkit.Btn(lang.T("btn.bots"), cbBots))
	u.otherBots(kb)
	navHome(kb)
	var rows []page.Row
	for _, k := range []string{"shop", "bots", "purchases", "balance"} {
		rows = append(rows, page.KV(lang.T("help."+k+".label"), lang.T("help."+k)))
	}
	sc := page.New("❓", lang.T("help.title")).Card(rows...).
		More(lang.T("help.how.title"), lang.T("help.how")).
		TextHTML(lang.T("help.cancel"))
	return show(c, sc, kb)
}

// onText handles text that is not a command and arrives outside a flow. A
// message shaped like a bot token is deleted at once even here: the only reason
// to send one is to buy, and a token must not stay in the chat.
func (u *UI) onText(c *botkit.Ctx) error {
	if !LooksLikeToken(c.Text()) {
		return u.home(c, "")
	}
	var sc *page.Page
	if u.deleteMessage(c) {
		sc = page.New("🔒", lang.T("token.stray_deleted"))
	} else {
		sc = page.New("⚠️", lang.T("token.stray_kept")).Warn(lang.T("buy.not_deleted"))
	}
	return c.ReplyScreen(sc.Text(lang.T("token.stray")),
		botkit.NewKb().Screen("shop_home").Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop)).Row(botkit.Home(cbHome)))
}

// onStale answers a button from an old message that no longer exists in this
// version of the bot.
func (u *UI) onStale(c *botkit.Ctx) error {
	_ = c.Answer(staleText(), true)
	return u.home(c, "")
}

// Profiler is the Bot API calls of the two texts Telegram shows about a bot.
type Profiler interface {
	GetMyDescription(ctx context.Context, languageCode string) (string, error)
	SetMyDescription(ctx context.Context, languageCode, text string) error
	GetMyShortDescription(ctx context.Context, languageCode string) (string, error)
	SetMyShortDescription(ctx context.Context, languageCode, text string) error
}

// SetProfile writes the bot's description and short description, each only
// when it differs from what Telegram has.
func (u *UI) SetProfile(ctx context.Context, api Profiler) error {
	one := func(key string, get func(context.Context, string) (string, error), set func(context.Context, string, string) error) error {
		want := lang.T(key)
		now, err := get(ctx, "")
		if err != nil || now == want {
			return err
		}
		return set(ctx, "", want)
	}
	return errors.Join(one("profile.description", api.GetMyDescription, api.SetMyDescription),
		one("profile.short", api.GetMyShortDescription, api.SetMyShortDescription))
}
