package run

import (
	"context"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/features"
	"github.com/mrjvadi/products/kit/tgfiles"
)

// Emoji is what a product hands EmojiLibrary.
type Emoji struct {
	Client   *tg.Client
	Token    string
	Pool     *pgxpool.Pool // the product's database, with emojilib's table
	Bus      *natsx.Conn   // nil: no search
	Instance string
	Switches Switches
	Log      *slog.Logger
}

// EmojiLibrary builds the bot's custom emoji library and takes CustomEmoji's
// place for the client: the pack goes on as before, and a send Telegram refuses
// for a custom emoji is made again with the plain one.
func EmojiLibrary(e Emoji) (*emojilib.Library, error) {
	base, err := ParseAPIBase(os.Getenv(EnvTelegramAPIBase))
	if err != nil {
		return nil, err
	}
	o := emojilib.Options{Store: emojilib.PGStore{Pool: e.Pool}, Telegram: tgfiles.New(e.Token, base, nil), Log: e.Log,
		On: func(ctx context.Context) bool { return e.Switches.On(ctx, features.EmojiLibraryKey) }}
	if e.Bus != nil {
		o.Search = emojilib.Platform{Bus: e.Bus.Raw(), Instance: e.Instance}
	}
	wearPack(e.Client, emoji.Default(), e.Switches, e.Log, emojilib.Fallback)
	return emojilib.New(o)
}
