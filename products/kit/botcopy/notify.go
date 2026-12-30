package botcopy

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/bottext"
)

// A notice travels through the notifier interfaces as one string: which text,
// and its values. The text is rendered only where it is sent, so the owner's
// wording can still fall back to the default when Telegram refuses it.
const refPrefix = "\x01bt:"

type notice struct {
	Key    string         `json:"k"`
	Values bottext.Values `json:"v"`
}

// Ref names a notice to be sent by a Notifier.
func Ref(key string, values bottext.Values) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(notice{key, values}) // strings only: it cannot fail
	return refPrefix + b.String()
}

// Sender is the Bot API call a Notifier needs; *tg.Client implements it.
type Sender interface {
	SendMessage(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error)
}

// Notifier sends notices to the people who run the bot.
type Notifier struct {
	words *Copy
	tg    Sender
	log   *slog.Logger
}

// Notifier sends this Copy's notices through t.
func (c *Copy) Notifier(t Sender, log *slog.Logger) *Notifier {
	return &Notifier{words: c, tg: t, log: log}
}

// Notify sends the notice to userID. A person who blocked the bot cannot be
// told; that is logged, never retried, and never blocks the caller's own job.
func (n *Notifier) Notify(ctx context.Context, userID int64, text string) {
	raw, ok := strings.CutPrefix(text, refPrefix)
	var m notice
	if !ok || json.Unmarshal([]byte(raw), &m) != nil {
		n.log.Warn("not a notice", "user", userID)
		return
	}
	err := n.words.Say(ctx, userID, m.Key, m.Values, func(html string) error {
		_, err := n.tg.SendMessage(ctx, userID, html, nil)
		return err
	})
	if err != nil {
		n.log.Info("notice not delivered", "user", userID, "err", err)
	}
}

// ChannelRefs builds the notices about a channel whose wording needs only its
// title; a product adds Lost, whose reasons are its own (kit/channels.Texts).
type ChannelRefs struct{}

// The keys of the channel notices.
const (
	KeyAdded        = "channel.added"
	KeyAddedNoRight = "channel.added_no_right"
	KeyLost         = "channel.lost"
	KeyRecovered    = "channel.recovered"
)

// Registered is what the person who made the bot admin hears.
func (ChannelRefs) Registered(title string) string {
	return Ref(KeyAdded, bottext.Values{"channel": title})
}

// RegisteredNoRight is Registered for a promotion without a needed right.
func (ChannelRefs) RegisteredNoRight(title string) string {
	return Ref(KeyAddedNoRight, bottext.Values{"channel": title})
}

// Recovered is said when a channel works again.
func (ChannelRefs) Recovered(title string) string {
	return Ref(KeyRecovered, bottext.Values{"channel": title})
}
