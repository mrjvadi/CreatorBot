package bot

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/manage"
)

// A management message is answered here by code and by nilopsd, never by the
// model: nothing a service answers can reach a prompt, start an action, be
// shared, learned or kept (SPEC-4).

// manageWait bounds one question to the broker.
const manageWait = 20 * time.Second

// Ops is the way to the platform's operations broker.
type Ops struct {
	Broker manage.Broker
	// Owners are who may manage; nilopsd checks its own list as well.
	Owners []int64
	// PanelURL is the panel's public address; "" when there is none.
	PanelURL string
}

// managed is what the bot remembers of management, in memory only.
type managed struct {
	mu      sync.Mutex
	waiting map[string]nilopsv1.ConfirmRequest
	// said are the bot's messages that carry a service's words.
	said map[[2]int64]bool
}

// maxManaged bounds both lists.
const maxManaged = 200

func (m *managed) wait(token string, r nilopsv1.ConfirmRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.waiting == nil || len(m.waiting) >= maxManaged {
		m.waiting = map[string]nilopsv1.ConfirmRequest{}
	}
	m.waiting[token] = r
}

// take gives a confirmation to its own owner, once.
func (m *managed) take(token string, owner int64) (nilopsv1.ConfirmRequest, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.waiting[token]
	if !ok || r.Owner != owner {
		return r, false
	}
	delete(m.waiting, token)
	return r, true
}

func (m *managed) say(chat, msg int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.said == nil || len(m.said) >= maxManaged {
		m.said = map[[2]int64]bool{}
	}
	m.said[[2]int64{chat, msg}] = true
}

func (m *managed) wasSaid(chat, msg int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.said[[2]int64{chat, msg}]
}

// mayManage is an owner, in their own chat, while the switch is on.
func (b *Bot) mayManage(v visit) bool {
	return v.private && v.group == nil && b.manager(v)
}

// manager is an owner while management is on, wherever they write.
func (b *Bot) manager(v visit) bool {
	return b.c.Ops != nil && v.set.Features.Management && slices.Contains(b.c.Ops.Owners, v.user.ID)
}

// notHere sends an owner who asks about the platform in a group to the private
// chat: nothing is asked of the broker and nothing is told.
func (b *Bot) notHere(ctx context.Context, v visit, m *tg.Message) (bool, error) {
	if !b.manager(v) || !typed(m) {
		return false, nil
	}
	if ask, ok := manage.Parse(m.Text); !ok || ask.Action == "" {
		return false, nil
	}
	v.reply = m.MessageID
	kb := botkit.NewKb().Row(tg.InlineKeyboardButton{Text: v.words.T("manage.private.button"), URL: "https://t.me/" + b.identity().Username})
	_, err := b.sendReply(ctx, v, escape(v.words.T("manage.private")), b.keys(ctx, v, "private", kb))
	return true, err
}

// typed is a message of the person's own words: nothing forwarded, sent through
// another bot or attached to a file.
func typed(m *tg.Message) bool {
	return m.Text != "" && m.ForwardOrigin == nil && m.ForwardFromChat == nil && m.ViaBot == nil && m.Document == nil &&
		m.Voice == nil && !otherMedia(m)
}

// manage takes an owner's management message. false leaves it an ordinary one.
func (b *Bot) manage(base, ctx context.Context, v visit, m *tg.Message) (bool, error) {
	if !b.mayManage(v) || !typed(m) {
		return false, nil
	}
	ask, ok := manage.Parse(m.Text)
	if !ok {
		return false, nil
	}
	v.reply = m.MessageID
	switch {
	case ask.Menu:
		return true, b.manageMenu(ctx, v)
	case ask.NeedBot:
		return true, b.line(ctx, v, v.words.T("manage.which"))
	case ask.Page != "":
		return true, b.line(ctx, v, b.panelOnly(v, ask.Page))
	}
	return true, b.manageRun(base, ctx, v, ask.Action, ask.Args)
}

// panelOnly is the answer for what is never done from a chat.
func (b *Bot) panelOnly(v visit, page string) string {
	if b.c.Ops.PanelURL == "" {
		return v.words.T("manage.panel.nolink")
	}
	return v.words.T("manage.panel", lang.V{"link": strings.TrimRight(b.c.Ops.PanelURL, "/") + "/#/" + page})
}

func (b *Bot) manageMenu(ctx context.Context, v visit) error {
	if !b.mayManage(v) {
		return b.help(ctx, v, 0)
	}
	kb := botkit.NewKb()
	for _, action := range []string{nilopsv1.ActionStatus, nilopsv1.ActionErrors, nilopsv1.ActionToday, nilopsv1.ActionLatest} {
		kb.Pack(botkit.Btn(v.words.T("manage.button."+action), "op:"+action))
	}
	_, err := b.sendReply(ctx, v, escape(v.words.T("manage.menu")), b.keys(ctx, v, "manage", kb))
	return err
}

// beside runs a question to the broker in the person's own lane, so that the
// others do not wait for it.
func (b *Bot) beside(base context.Context, ctx context.Context, v visit, f func(context.Context)) error {
	if !b.lanes.add(base, v.talk(), f) {
		return b.line(ctx, v, v.words.T("run.busy"))
	}
	return nil
}

func (b *Bot) manageRun(base, ctx context.Context, v visit, action string, args map[string]string) error {
	return b.beside(base, ctx, v, func(ctx context.Context) {
		qctx, cancel := context.WithTimeout(ctx, manageWait)
		defer cancel()
		res, err := b.c.Ops.Broker.Run(qctx, nilopsv1.RunRequest{Owner: v.user.ID, Action: action, Args: args, Lang: screenLang(v.set, v.person)})
		if err != nil {
			b.c.Log.Info("broker", "action", action, "err", err)
			res = nilopsv1.Reply{Text: brokerFailed(v, err)}
		}
		var kb *tg.InlineKeyboardMarkup
		if c := res.Confirm; c != nil {
			b.managed.wait(c.Token, nilopsv1.ConfirmRequest{Owner: v.user.ID, Token: c.Token, Action: c.Action, Args: c.Args})
			ask := botkit.NewKb().Pack(botkit.BtnPrimary(v.words.T("manage.yes"), "opy:"+c.Token),
				botkit.Btn(v.words.T("manage.no"), "opn:"+c.Token))
			kb = b.keys(ctx, v, "manageconfirm", ask)
		}
		sent, err := b.sendReply(ctx, v, escape(res.Text), kb)
		if err != nil {
			b.c.Log.Info("send", "err", err)
			return
		}
		b.managed.say(v.chat, sent.MessageID)
	})
}

func brokerFailed(v visit, err error) string {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodePermissionDenied:
		return v.words.T("manage.refused")
	case errorsv1.CodeFailedPrecondition:
		return v.words.T("run.expired")
	}
	return v.words.T("manage.down")
}

// managePress takes the buttons of management.
func (b *Bot) managePress(base, ctx context.Context, v visit, edit int64, name, arg string) error {
	if !b.mayManage(v) {
		return nil
	}
	v.reply = edit
	if name == "op" {
		return b.manageRun(base, ctx, v, arg, nil)
	}
	r, ok := b.managed.take(arg, v.user.ID)
	if !ok {
		return b.show(ctx, v.chat, edit, escape(v.words.T("run.expired")), nil)
	}
	r.Yes, r.Lang = name == "opy", screenLang(v.set, v.person)
	return b.beside(base, ctx, v, func(ctx context.Context) {
		qctx, cancel := context.WithTimeout(ctx, manageWait)
		defer cancel()
		res, err := b.c.Ops.Broker.Confirm(qctx, r)
		if err != nil {
			b.c.Log.Info("broker", "action", r.Action, "err", err)
			res = nilopsv1.Reply{Text: brokerFailed(v, err)}
		}
		if err := b.show(ctx, v.chat, edit, escape(res.Text), nil); err != nil {
			b.c.Log.Info("edit", "err", err)
		}
		b.managed.say(v.chat, edit)
	})
}
