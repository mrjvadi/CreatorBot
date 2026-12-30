// Package botui is walletbot's Telegram interface: handlers, texts and
// keyboards. It holds no state of its own (flows and confirm tokens live in
// botkit's store) and reaches the platform only through Backend.
package botui

import (
	"context"
	"fmt"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/botbuttons"
)

// PayloadTopup is the one /start deep-link payload walletbot acts on: it opens
// the top-up flow. creatorbot and adsbot link to it.
const PayloadTopup = "topup"

// Config is what the UI needs besides the backend.
type Config struct {
	// TopupAddress is the platform's TON deposit address (TON_DEPOSIT_ADDRESS,
	// the same value creator watches). Empty turns the top-up flow off.
	TopupAddress string

	// CreatorURL and AdsURL are deep links to the sibling bots; "" hides the
	// button.
	CreatorURL string
	AdsURL     string
	// CreatorName and AdsName, when set, give the sibling's @username as it is
	// now; it replaces the URL above.
	CreatorName, AdsName func() string

	// Switches is what platformbots has switched off; nil leaves everything on.
	Switches *pbot.Client
	// Buttons is the operator's arrangement; nil leaves every keyboard as built.
	Buttons *botbuttons.Applier
}

// UI wires handlers to a Backend.
type UI struct {
	be  Backend
	cfg Config
	now func() time.Time // relative dates; a test may pin it
}

// New builds the UI.
func New(be Backend, cfg Config) *UI { return &UI{be: be, cfg: cfg, now: time.Now} }

const (
	pickRequestID = 1
	stmtPage      = 8
	wdPage        = 5
	maxMemoBytes  = walletv1.MaxMemoBytes

	flowTopup   = "topup.amount"
	flowSendAmt = "send.amount"
	flowSendTo  = "send.to"
	flowWdAmt   = "wd.amount"
	flowWdAddr  = "wd.addr"
	flowWdMemo  = "wd.memo"
)

// Commands are the bot's own parameterless commands for botkit's SetCommands
// (start, help and cancel are added by botkit).
func Commands() []tg.BotCommand {
	return []tg.BotCommand{
		{Command: "balance", Description: cmdBalance},
		{Command: "topup", Description: cmdTopup},
	}
}

// Router builds the routes.
func (u *UI) Router() *botkit.Router {
	r := botkit.NewRouter()
	r.Command("start", u.start).
		Command("menu", u.home).
		Command("help", u.help).
		Command("cancel", u.cancel).
		Command("balance", u.balance).
		Command("topup", u.topupStart)
	r.Callback(pbot.CbJoined, func(c *botkit.Ctx) error { return u.cfg.Switches.Rejoin(c, u.home) })
	r.Callback("m:home", u.home).
		Callback("m:bal", u.balance).
		Callback("m:topup", u.topupStart).
		Callback("m:send", u.sendStart).
		Callback("m:wd", u.wdMenu).
		Callback("st:", u.statement).
		Callback("tp:q:", u.topupQuick).
		Callback("tp:ok:", u.topupConfirmed).
		Callback("tp:list", u.topupList).
		Callback("tp:show:", u.topupShow).
		Callback("sd:ok:", u.sendConfirmed).
		Callback(retrySend, u.sendConfirmed).
		Callback("wd:new", u.wdNew).
		Callback("wd:nomemo", u.wdNoMemo).
		Callback("wd:ok:", u.wdConfirmed).
		Callback(retryWithdraw, u.wdConfirmed).
		Callback("wl:", u.wdList).
		Callback("wc:ask:", u.wdCancelAsk).
		Callback("wc:ok:", u.wdCancelConfirmed).
		Callback("x:", func(c *botkit.Ctx) error { return nil }).
		Callback(botkit.CopyNoop, func(c *botkit.Ctx) error { return nil })
	// Any other callback_data is a button from an older message: say so and
	// show the menu, never a silent nothing. (The longest prefix wins, so
	// this empty prefix only catches what no route above claims.)
	r.Callback(botbuttons.Route, u.cfg.Buttons.Handler(u.stale))
	r.Callback("", u.stale)
	r.Step(u.step)
	r.Text(u.home)
	r.Guard(u.cfg.Switches.Guard(Switches))
	return r
}

// stale answers a button no route knows.
func (u *UI) stale(c *botkit.Ctx) error {
	_ = c.Answer(staleText, true)
	return u.home(c)
}

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }

// show edits the pressed message on a callback and sends a new one otherwise.
func show(c *botkit.Ctx, p *page.Page, kb *botkit.Kb) error {
	if c.Callback != nil {
		return c.EditScreen(p, kb)
	}
	return c.ReplyScreen(p, kb)
}

// result sends a money result as a new message so the receipt stays.
func result(c *botkit.Ctx, p *page.Page, kb *botkit.Kb) error { return c.ReplyScreen(p, kb) }

// confirming is the instant answer to a confirm press.
func confirming(c *botkit.Ctx) { _ = c.Answer(tConfirming, false) }

// navKb is a keyboard that is only navigation: back one level (when given)
// and the menu.
func navKb(back string) *botkit.Kb {
	if back == "" {
		return botkit.NewKb().Screen("nav").Row(botkit.Home("m:home"))
	}
	return botkit.NewKb().Screen("nav_back").Row(botkit.Back(back), botkit.Home("m:home"))
}

// Profile is the Bot API calls of the bot's two descriptions; *tg.Client
// implements it.
type Profile interface {
	GetMyDescription(ctx context.Context, languageCode string) (string, error)
	SetMyDescription(ctx context.Context, languageCode, text string) error
	GetMyShortDescription(ctx context.Context, languageCode string) (string, error)
	SetMyShortDescription(ctx context.Context, languageCode, text string) error
}

// SetProfile writes what Telegram shows before /start and on the bot's
// profile, only where it differs: Telegram limits how often it may be set.
func SetProfile(ctx context.Context, api Profile) error {
	for _, d := range []struct {
		want string
		get  func(context.Context, string) (string, error)
		set  func(context.Context, string, string) error
	}{
		{profileLong, api.GetMyDescription, api.SetMyDescription},
		{profileShort, api.GetMyShortDescription, api.SetMyShortDescription},
	} {
		now, err := d.get(ctx, "")
		if err != nil {
			return fmt.Errorf("botui: reading the description: %w", err)
		}
		if now == d.want {
			continue
		}
		if err := d.set(ctx, "", d.want); err != nil {
			return fmt.Errorf("botui: setting the description: %w", err)
		}
	}
	return nil
}
