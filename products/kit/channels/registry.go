package channels

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Telegram is the part of the Bot API the registry uses; *tg.Client implements it.
type Telegram interface {
	GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error)
	GetChat(ctx context.Context, ref string) (tg.Chat, error)
	LeaveChat(ctx context.Context, chatID int64) error
}

// Store is what the registry needs of the product's data; PG implements the
// channel part, the product answers who its admins are.
type Store interface {
	IsAdmin(ctx context.Context, id int64) (bool, error)
	// Owners are told about losses besides the person who added the channel.
	Owners(ctx context.Context) ([]int64, error)
	Channel(ctx context.Context, chatID int64) (Channel, error)
	Channels(ctx context.Context) ([]Channel, error)
	Observe(ctx context.Context, o Observation) (Outcome, error)
}

// Notifier sends a private message to someone who runs the bot. A failure
// (the person blocked the bot) is the notifier's to log.
type Notifier interface {
	Notify(ctx context.Context, userID int64, text string)
}

// Texts are the sentences of the four notices, in the product's language.
type Texts interface {
	Registered(title string) string
	RegisteredNoRight(title string) string
	Lost(title, reason string) string
	Recovered(title string) string
}

// Options is what differs between products.
type Options struct {
	// Need is the rights the product cannot work without.
	Need Need
	// NoticesOn reports whether the owner wants loss and recovery notices; nil
	// means always.
	NoticesOn func(ctx context.Context) bool
	// After runs once for each registration or recovery that left the channel
	// healthy (the member bot makes an invite link there); nil does nothing.
	After func(ctx context.Context, c Channel)
	// OnLost runs once when a channel goes lost; nil does nothing.
	OnLost func(ctx context.Context, c Channel)
}

// Registry is safe for concurrent use.
type Registry struct {
	tg    Telegram
	st    Store
	out   Notifier
	txt   Texts
	opt   Options
	botID int64
	now   func() time.Time
	log   *slog.Logger
}

// New builds a registry. botID is the bot's own Telegram id.
func New(t Telegram, s Store, n Notifier, txt Texts, opt Options, botID int64, now func() time.Time, log *slog.Logger) *Registry {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Registry{tg: t, st: s, out: n, txt: txt, opt: opt, botID: botID, now: now, log: log}
}

// OnMyChatMember reacts to the bot's own standing changing in a chat.
func (r *Registry) OnMyChatMember(ctx context.Context, u tg.ChatMemberUpdated) {
	if u.Chat.Type == "private" {
		return // a person blocking the bot says nothing about a channel
	}
	_, err := r.st.Channel(ctx, u.Chat.ID)
	switch {
	case err == nil:
		r.observe(ctx, r.observation(u.Chat, u.NewChatMember, 0))
	case errors.Is(err, pgstore.ErrNotFound):
		r.consider(ctx, u)
	default:
		r.log.Warn("channel lookup", "chat", u.Chat.ID, "err", err)
	}
}

func (r *Registry) observation(c tg.Chat, m tg.ChatMember, by int64) Observation {
	creator := m.Status == "creator"
	rights := Rights{InviteUsers: m.CanInviteUsers || creator, PostMessages: m.CanPostMessages || creator,
		EditMessages: m.CanEditMessages || creator, DeleteMessage: m.CanDeleteMessages || creator}
	s := StandingOf(m.Status, rights, r.opt.Need)
	return Observation{ChatID: c.ID, Title: c.Title, Username: c.Username, OK: s.OK, Reason: s.Reason,
		IsAdmin: m.Status == "administrator" || creator, Rights: rights, By: by, At: r.now()}
}

// consider is rule M3 for a chat the bot has not met: registered only when the
// person who promoted the bot is an admin of THIS bot; otherwise the bot leaves
// and records nothing.
func (r *Registry) consider(ctx context.Context, u tg.ChatMemberUpdated) {
	st := u.NewChatMember.Status
	if st == "left" || st == "kicked" {
		return // never met it, nothing to forget
	}
	allowed, err := r.st.IsAdmin(ctx, u.From.ID)
	if err != nil {
		r.log.Warn("checking who promoted the bot", "chat", u.Chat.ID, "err", err)
		return // cannot tell: add nothing (staying is harmless, adding is not)
	}
	if !allowed {
		r.leave(ctx, u.Chat.ID)
		return
	}
	if st != "administrator" && st != "creator" {
		return // an admin added the bot as a plain member; it registers once promoted
	}
	r.observe(ctx, r.observation(u.Chat, u.NewChatMember, u.From.ID))
}

func (r *Registry) leave(ctx context.Context, chat int64) {
	if err := r.tg.LeaveChat(ctx, chat); err != nil {
		r.log.Warn("leaving a chat promoted by a stranger", "chat", chat, "err", err)
		return
	}
	r.log.Info("left a chat promoted by someone who is not an admin of this bot", "chat", chat)
}

// observe records and acts on the outcome: tell people, run the product's hook.
func (r *Registry) observe(ctx context.Context, o Observation) {
	out, err := r.st.Observe(ctx, o)
	if err != nil {
		r.log.Warn("recording a channel", "chat", o.ChatID, "err", err)
		return
	}
	c := out.Channel
	switch {
	case out.Created && c.OK():
		r.out.Notify(ctx, c.AddedBy, r.txt.Registered(c.Title))
		r.after(ctx, c)
	case out.Created:
		r.out.Notify(ctx, c.AddedBy, r.txt.RegisteredNoRight(c.Title))
	case out.WentLost:
		r.tell(ctx, c, r.txt.Lost(c.Title, c.Reason))
		if r.opt.OnLost != nil {
			r.opt.OnLost(ctx, c)
		}
	case out.Recovered:
		r.tell(ctx, c, r.txt.Recovered(c.Title))
		r.after(ctx, c)
	}
}

func (r *Registry) after(ctx context.Context, c Channel) {
	if r.opt.After != nil {
		r.opt.After(ctx, c)
	}
}

// tell sends a state notice to who added the channel and to the owners, unless
// the owner switched notices off.
func (r *Registry) tell(ctx context.Context, c Channel, text string) {
	if r.opt.NoticesOn != nil && !r.opt.NoticesOn(ctx) {
		return
	}
	ids := []int64{c.AddedBy}
	owners, err := r.st.Owners(ctx)
	if err != nil {
		r.log.Warn("listing owners to notify", "err", err)
	}
	for _, id := range owners {
		if id != c.AddedBy {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		r.out.Notify(ctx, id, text)
	}
}

// Recheck asks Telegram about the bot's own standing in one channel and
// records the answer. An answer that proves the bot is out of the chat is a
// loss; a Telegram that does not answer changes nothing and is the error.
func (r *Registry) Recheck(ctx context.Context, chatID int64) (Channel, error) {
	cur, err := r.st.Channel(ctx, chatID)
	if err != nil {
		return Channel{}, err
	}
	cm, err := r.tg.GetChatMember(ctx, chatID, r.botID)
	if err != nil && !outOfChat(err) {
		return Channel{}, err
	}
	title, username := cur.Title, cur.Username
	if ch, cerr := r.tg.GetChat(ctx, strconv.FormatInt(chatID, 10)); cerr == nil && ch.Title != "" {
		title, username = ch.Title, ch.Username
	}
	if err != nil { // the bot cannot see the chat any more
		cm = tg.ChatMember{Status: "left"}
	}
	r.observe(ctx, r.observation(tg.Chat{ID: chatID, Title: title, Username: username}, cm, cur.AddedBy))
	return r.st.Channel(ctx, chatID)
}

// outOfChat reports a Telegram error that means "the bot is not in that chat".
func outOfChat(err error) bool {
	var api *tg.APIError
	if !errors.As(err, &api) {
		return false
	}
	d := strings.ToLower(api.Description)
	return api.Code == 403 || strings.Contains(d, "chat not found") || strings.Contains(d, "bot is not a member") ||
		strings.Contains(d, "bot was kicked")
}

// Sweep re-checks every channel one after the other, for losses no event told.
func (r *Registry) Sweep(ctx context.Context) {
	cs, err := r.st.Channels(ctx)
	if err != nil {
		r.log.Warn("listing channels to sweep", "err", err)
		return
	}
	for _, c := range cs {
		if ctx.Err() != nil {
			return
		}
		if _, err := r.Recheck(ctx, c.ChatID); err != nil && ctx.Err() == nil {
			r.log.Info("sweep: could not check a channel", "chat", c.ChatID, "err", err)
		}
	}
}
