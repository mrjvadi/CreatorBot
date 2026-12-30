package forcejoin

import (
	"context"
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Words is how one wall reads. Data is the callback of «عضو شدم»: the product
// validates what it carries again.
type Words struct {
	Prefix, Default string // before a lock's title; the title of an unnamed lock
	Joined, Data    string
	Style           string // of the «عضو شدم» button
	// SkipUnlinked leaves out a lock with no link; otherwise it is a button
	// that runs the check again, so a press is at least answered.
	SkipUnlinked bool
}

type chatEntry struct {
	title, url string
	at         time.Time
}

// chatTTL is how long a chat's name and address are kept.
const chatTTL = 10 * time.Minute

// Keyboard is one button per missing, unchecked and offered item, then «عضو
// شدم».
func (e *Engine) Keyboard(ctx context.Context, r Result, w Words) *tg.InlineKeyboardMarkup {
	kb := &tg.InlineKeyboardMarkup{}
	for _, list := range [][]Item{r.Missing, r.Unknown, r.Offered} {
		for _, it := range list {
			if b, ok := e.button(ctx, it, w); ok {
				kb.InlineKeyboard = append(kb.InlineKeyboard, []tg.InlineKeyboardButton{b})
			}
		}
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, []tg.InlineKeyboardButton{{Text: w.Joined, CallbackData: w.Data, Style: w.Style}})
	return kb
}

// button draws one item. A product's own item is drawn exactly as given: an
// ad's link carries its attribution.
func (e *Engine) button(ctx context.Context, it Item, w Words) (tg.InlineKeyboardButton, bool) {
	if it.LockID == 0 {
		return tg.InlineKeyboardButton{Text: it.Title, URL: it.URL, Style: it.Style}, it.URL != ""
	}
	title, link := it.Title, it.URL
	if it.ChatID != 0 && (title == "" || link == "") {
		c := e.chat(ctx, it.ChatID)
		if title == "" {
			title = c.title
		}
		if link == "" {
			link = c.url
		}
	}
	if title == "" {
		title = w.Default
	} else {
		title = w.Prefix + title
	}
	switch {
	case link != "":
		return tg.InlineKeyboardButton{Text: title, URL: link, Style: it.Style}, true
	case w.SkipUnlinked:
		return tg.InlineKeyboardButton{}, false
	}
	return tg.InlineKeyboardButton{Text: title, CallbackData: w.Data}, true
}

func (e *Engine) chat(ctx context.Context, id int64) chatEntry {
	e.mu.Lock()
	c, ok := e.chats[id]
	e.mu.Unlock()
	if ok && e.cfg.Now().Sub(c.at) < chatTTL {
		return c
	}
	c = chatEntry{at: e.cfg.Now()}
	if e.cfg.Chats != nil {
		if got, err := e.cfg.Chats.GetChat(ctx, strconv.FormatInt(id, 10)); err == nil {
			c.title = got.Title
			if got.Username != "" {
				c.url = "https://t.me/" + got.Username
			}
		}
	}
	e.mu.Lock()
	e.chats[id] = c
	e.mu.Unlock()
	return c
}
