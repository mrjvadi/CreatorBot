package botkit

import (
	"context"
	"log/slog"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Ctx is one update in flight.
type Ctx struct {
	ctx      context.Context
	Bot      *Bot
	Update   tg.Update
	Message  *tg.Message       // the message, or the one a callback's button sits on
	Callback *tg.CallbackQuery // nil for a message
	UserID   int64
	ChatID   int64
	MsgID    int64 // message to edit on a callback; the incoming message otherwise
	Args     string
	Data     string // callback data after the matched prefix
	Log      *slog.Logger

	answered bool
}

// Context is the handler's deadline-bound context.
func (c *Ctx) Context() context.Context { return c.ctx }

// Sender is the Telegram user behind this update, with the name and username
// Telegram put on it; the zero User when the update carries none. On a
// callback it is the presser, never the author of the message the button
// sits on.
func (c *Ctx) Sender() tg.User {
	switch {
	case c.Callback != nil:
		return c.Callback.From
	case c.Message != nil && c.Message.From != nil:
		return *c.Message.From
	default:
		return tg.User{}
	}
}

// Text is the incoming message text ("" for a callback).
func (c *Ctx) Text() string {
	if c.Callback != nil || c.Message == nil {
		return ""
	}
	return c.Message.Text
}

// Reply sends HTML text (escape user data with Esc). markup may be a *Kb, a
// *tg.InlineKeyboardMarkup, a *ReplyKb, RemoveKb() or nil.
func (c *Ctx) Reply(text string, markup any) error {
	_, err := c.Bot.sender.Send(c.ctx, c.ChatID, text, markup)
	return err
}

// Edit is menu navigation: edit the pressed message, or send a new one when it
// cannot be edited. "Not modified" and deleted-message errors never surface.
func (c *Ctx) Edit(text string, markup any) error {
	return c.Bot.sender.EditOrSend(c.ctx, c.ChatID, c.MsgID, text, markup)
}

// Answer answers the callback (a toast, or an alert box). Done automatically
// with an empty toast after the handler if you did not.
func (c *Ctx) Answer(text string, alert bool) error {
	if c.Callback == nil || c.answered {
		return nil
	}
	c.answered = true
	return c.Bot.sender.AnswerCallback(c.ctx, c.Callback.ID, text, alert)
}

// Expired tells the user, politely, that what they pressed or typed is stale.
func (c *Ctx) Expired() error {
	msg := c.Bot.cfg.Messages.Expired
	if c.Callback != nil {
		return c.Answer(msg, true)
	}
	return c.Reply(Esc(msg), nil)
}

// Fail shows err to the user through table (Humanize) and logs the detail.
func (c *Ctx) Fail(err error, table ErrTable) error {
	text, _ := Humanize(c.Log, table, err)
	return c.Reply(text, nil)
}

// SetFlow starts or replaces the user's conversation state.
func (c *Ctx) SetFlow(name string, data any) error {
	if c.Bot.states == nil {
		return errNoStore
	}
	return c.Bot.states.Set(c.ctx, c.UserID, name, data)
}

// Flow reads the state without consuming it; ErrExpired when there is none.
func (c *Ctx) Flow() (Flow, error) {
	if c.Bot.states == nil {
		return Flow{}, errNoStore
	}
	return c.Bot.states.Get(c.ctx, c.UserID)
}

// TakeFlow reads and clears the state atomically: use it on Confirm. Of two
// presses exactly one gets the flow; the other gets ErrExpired.
func (c *Ctx) TakeFlow() (Flow, error) {
	if c.Bot.states == nil {
		return Flow{}, errNoStore
	}
	return c.Bot.states.Take(c.ctx, c.UserID)
}

// ClearFlow drops the state.
func (c *Ctx) ClearFlow() error {
	if c.Bot.states == nil {
		return nil
	}
	return c.Bot.states.Clear(c.ctx, c.UserID)
}

// IssueToken stores payload server side for this user and returns the full
// callback_data "prefix"+token (checked against 64 bytes).
func (c *Ctx) IssueToken(prefix, action string, payload any) (string, error) {
	if c.Bot.tokens == nil {
		return "", errNoStore
	}
	tok, err := c.Bot.tokens.Issue(c.ctx, c.UserID, action, payload)
	if err != nil {
		return "", err
	}
	return Data(prefix, tok)
}

// RedeemToken consumes the token in Ctx.Data (the part after the callback
// prefix) for this user. ErrExpired / ErrWrongUser can be returned as is.
func (c *Ctx) RedeemToken() (Redemption, error) {
	if c.Bot.tokens == nil {
		return Redemption{}, errNoStore
	}
	return c.Bot.tokens.Redeem(c.ctx, c.UserID, c.Data)
}

type botkitErr string

func (e botkitErr) Error() string { return string(e) }

const errNoStore = botkitErr("botkit: Config.Store is not set")
