package emojilib

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/tgfiles"
)

// Telegram is what the library asks the product's own bot; *tgfiles.Client is one.
type Telegram interface {
	CustomEmojiStickers(ctx context.Context, ids []string) ([]tgfiles.Sticker, error)
	StickerSet(ctx context.Context, name string) (tgfiles.StickerSet, error)
	Download(ctx context.Context, fileID string, max int64) ([]byte, error)
}

// Options are what a Library is built from. Store and Telegram are required.
type Options struct {
	Store    Store
	Telegram Telegram
	// Search asks the platform; nil: the bot cannot search.
	Search Searcher
	// On is the features.EmojiLibraryKey switch; nil: on.
	On  func(context.Context) bool
	Log *slog.Logger
	Now func() time.Time
}

// Library is one bot's custom emoji.
type Library struct {
	Options
	stickers *stickerCache
	files    *fileCache
}

// New builds a Library.
func New(o Options) (*Library, error) {
	if o.Store == nil || o.Telegram == nil {
		return nil, errors.New("emojilib: a store and a Telegram client are required")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Library{Options: o, stickers: newStickerCache(o.Now), files: newFileCache(fileCacheBytes)}, nil
}

// Enabled reports the switch.
func (l *Library) Enabled(ctx context.Context) bool { return l.On == nil || l.On(ctx) }

// Capture keeps the custom emoji of a message and returns how many were new.
// The caller has already checked that actor is an admin of the bot.
func (l *Library) Capture(ctx context.Context, actor int64, m *tg.Message) (int, error) {
	if m == nil || !l.Enabled(ctx) {
		return 0, nil
	}
	var ids []string
	for _, e := range slices.Concat(m.Entities, m.CaptionEntities) {
		if e.Type == "custom_emoji" && ValidID(e.CustomEmojiID) && !slices.Contains(ids, e.CustomEmojiID) {
			ids = append(ids, e.CustomEmojiID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	list, err := l.Describe(ctx, ids)
	if err != nil {
		return 0, err
	}
	return l.keep(ctx, actor, FromMessage, list)
}

func (l *Library) keep(ctx context.Context, actor int64, source string, list []Emoji) (int, error) {
	for i := range list {
		list[i].AddedBy, list[i].Source = actor, source
	}
	return l.Store.Add(ctx, list)
}

// Keep saves one emoji picked from a set or a search.
func (l *Library) Keep(ctx context.Context, actor int64, id string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	list, err := l.Describe(ctx, []string{id})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	_, err = l.keep(ctx, actor, FromPick, list)
	return err
}

var setNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// ParseSetLink reads the name out of t.me/addemoji/<name> (or
// tg://addemoji?set=<name>) and refuses every other address.
func ParseSetLink(link string) (string, error) {
	link = strings.TrimSpace(link)
	if len(link) > 200 {
		return "", ErrBadLink
	}
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || u.User != nil || u.Fragment != "" {
		return "", ErrBadLink
	}
	name := setOf(u)
	if !setNameRE.MatchString(name) {
		return "", ErrBadLink
	}
	return name, nil
}

// setOf is the set name an add-emoji address carries, "" for any other one.
func setOf(u *url.URL) string {
	switch {
	case u.Scheme == "tg" && u.Host == "addemoji":
		return u.Query().Get("set")
	case (u.Scheme == "https" || u.Scheme == "http") && (u.Host == "t.me" || u.Host == "telegram.me"):
		if rest, ok := strings.CutPrefix(u.Path, "/addemoji/"); ok {
			return strings.TrimSuffix(rest, "/")
		}
	}
	return ""
}

// Set is the custom emoji of a public set, in its order.
func (l *Library) Set(ctx context.Context, name string) (string, []Emoji, error) {
	if !setNameRE.MatchString(name) {
		return "", nil, ErrBadLink
	}
	set, err := l.Telegram.StickerSet(ctx, name)
	if err != nil {
		var api *tg.APIError
		if errors.As(err, &api) && api.Code == 400 {
			return "", nil, ErrNotFound
		}
		return "", nil, fmt.Errorf("emojilib: reading a set: %w", err)
	}
	if set.StickerType != "custom_emoji" {
		return "", nil, ErrNotEmoji
	}
	return set.Title, l.remember(set.Stickers), nil
}

// AddSet keeps a whole set by its link and returns its title and how many
// emoji were new.
func (l *Library) AddSet(ctx context.Context, actor int64, link string) (string, int, error) {
	name, err := ParseSetLink(link)
	if err != nil {
		return "", 0, err
	}
	title, list, err := l.Set(ctx, name)
	if err != nil {
		return "", 0, err
	}
	added, err := l.keep(ctx, actor, FromLink, list)
	if err == nil && added == 0 && len(list) > 0 {
		have, lerr := l.Store.List(ctx)
		if lerr == nil && len(have) >= MaxKept {
			err = ErrFull
		}
	}
	return title, added, err
}

// Describe looks custom emoji ids up with the bot's own token, in the order
// asked; an id Telegram does not know is left out.
func (l *Library) Describe(ctx context.Context, ids []string) ([]Emoji, error) {
	var missing []string
	for _, id := range ids {
		if _, ok := l.stickers.get(id); !ok {
			missing = append(missing, id)
		}
	}
	for chunk := range slices.Chunk(missing, 200) {
		got, err := l.Telegram.CustomEmojiStickers(ctx, chunk)
		if err != nil {
			return nil, fmt.Errorf("emojilib: looking emoji up: %w", err)
		}
		l.remember(got)
	}
	out := make([]Emoji, 0, len(ids))
	for _, id := range ids {
		if s, ok := l.stickers.get(id); ok {
			if e, ok := fromSticker(s); ok {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// remember caches stickers and returns those that are usable custom emoji.
func (l *Library) remember(list []tgfiles.Sticker) []Emoji {
	out := make([]Emoji, 0, len(list))
	for _, s := range list {
		if e, ok := fromSticker(s); ok {
			l.stickers.put(s)
			out = append(out, e)
		}
	}
	return out
}

func fromSticker(s tgfiles.Sticker) (Emoji, bool) {
	if s.Type != "custom_emoji" || !ValidID(s.CustomEmojiID) || !ValidAlt(s.Emoji) {
		return Emoji{}, false
	}
	kind := KindStatic
	switch {
	case s.IsVideo:
		kind = KindVideo
	case s.IsAnimated:
		kind = KindAnimated
	}
	return Emoji{ID: s.CustomEmojiID, Alt: s.Emoji, Set: s.SetName, Kind: kind, Repaint: s.NeedsRepainting}, true
}

// SavedText is what an admin is told after their message was captured, in the
// language of code.
func SavedText(code string, n int) string {
	return lang.Kit().Printer(code).T("emoji.saved", lang.V{"count": n})
}
