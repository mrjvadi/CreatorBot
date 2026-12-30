// Package hubbot is the hub bot's one job besides lending its identity to the
// Login Widget: handing out one-time login links in a private chat.
//
// Only ONE replica may poll a bot token (Telegram allows one getUpdates
// consumer), so this runs only when HUB_BOT_POLL=true, like memberbot's
// POLL_UPDATES. Neither the token nor the link is ever logged.
package hubbot

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/panel/internal/loginlink"
)

// Poller reads the hub bot's messages and answers login requests.
type Poller struct {
	Bot       *tg.Client
	Links     *loginlink.Service
	PublicURL string
	Log       *slog.Logger
	// Wait is the long-poll timeout (default 30s) and Backoff the pause after
	// an error (default 3s); tests shorten them.
	Wait    time.Duration
	Backoff time.Duration
}

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	if p.Wait == 0 {
		p.Wait = 30 * time.Second
	}
	if p.Backoff == 0 {
		p.Backoff = 3 * time.Second
	}
	var offset int64
	for ctx.Err() == nil {
		ups, err := p.Bot.GetUpdatesFor(ctx, offset, p.Wait, []string{"message"})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.Log.Warn("hub bot poll failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(p.Backoff):
			}
			continue
		}
		for _, u := range ups {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			if u.Message != nil {
				p.handle(ctx, u.Message)
			}
		}
	}
}

const (
	textLogin = "برای ورود به پنل روی دکمهٔ زیر بزنید. این لینک فقط ۵ دقیقه معتبر است و فقط یک بار کار می‌کند. آن را برای کسی نفرستید."
	textHelp  = "سلام! من ربات ورود به پنل هستم. اگر دکمهٔ ورودِ تلگرام در سایت کار نکرد، دستور /login را بفرستید تا لینکِ ورودِ یک‌بارمصرف بگیرید."
	textSlow  = "درخواست‌های ورودِ شما زیاد بوده. یک دقیقه صبر کنید و دوباره امتحان کنید."
	textBtn   = "ورود به پنل"
)

func (p *Poller) handle(ctx context.Context, m *tg.Message) {
	// Private chats only; and from.id must be the chat itself, which is what
	// makes it the person the link will be bound to.
	if m.Chat.Type != "private" || m.From == nil || m.From.IsBot || m.From.ID != m.Chat.ID {
		return
	}
	cmd, arg := parse(m.Text)
	switch {
	case cmd == "/login", cmd == "/start" && arg == "login":
		p.sendLink(ctx, m.From.ID)
	case cmd == "/start":
		p.send(ctx, m.Chat.ID, textHelp, nil)
	}
}

// parse splits "/cmd@bot arg" into the command (without @bot) and its argument.
func parse(text string) (cmd, arg string) {
	f := strings.Fields(text)
	if len(f) == 0 || !strings.HasPrefix(f[0], "/") {
		return "", ""
	}
	cmd = f[0]
	if i := strings.IndexByte(cmd, '@'); i >= 0 {
		cmd = cmd[:i]
	}
	if len(f) > 1 {
		arg = f[1]
	}
	return cmd, arg
}

func (p *Poller) sendLink(ctx context.Context, uid int64) {
	tok, err := p.Links.Issue(uid)
	if errors.Is(err, loginlink.ErrRateLimited) {
		p.send(ctx, uid, textSlow, nil)
		return
	}
	if err != nil {
		p.Log.Error("login link", "err", err)
		return
	}
	kb := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{
		{Text: textBtn, URL: p.PublicURL + "/auth/link?t=" + url.QueryEscape(tok)},
	}}}
	p.send(ctx, uid, textLogin, kb)
	p.Log.Info("login link sent", "telegram_id", uid)
}

func (p *Poller) send(ctx context.Context, chat int64, text string, kb *tg.InlineKeyboardMarkup) {
	if _, err := p.Bot.SendMessage(ctx, chat, text, kb); err != nil && ctx.Err() == nil {
		p.Log.Warn("hub bot send failed", "err", err)
	}
}
