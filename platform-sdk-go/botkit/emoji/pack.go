// Package emoji is the bots' custom emoji pack: which plain emoji each
// animated one stands for, the ids Telegram gave them, and a tg.Middleware
// that puts them into finished messages, so no text has to be written for it
// and the plain emoji always remains as the fallback.
//
// pack.json is filled in by devstack/cmd/emojipack. While it holds no id,
// nothing is changed.
//
// Telegram's rule (https://core.telegram.org/bots/api#messageentity, 2026-12):
// custom emoji work for bots with a username bought on Fragment, or in messages
// the bot sends to private, group and supergroup chats when the bot's owner has
// Telegram Premium. The API has no way to ask, so the Writer finds out from
// what Telegram sends back.
package emoji

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Entry is one animated emoji of the pack.
type Entry struct {
	// Key is the concept, and the file name <number>_<key>.webm.
	Key string `json:"key"`
	// Emoji is the plain emoji the sticker is registered with and the fallback
	// of Emoji(key). It is different for every entry.
	Emoji string `json:"emoji"`
	// Replaces are the plain emoji this one takes the place of. One written
	// with U+FE0F is replaced in text only when the text has it too: without it
	// Telegram may not take it for an emoji.
	Replaces []string `json:"replaces"`
	// LabelOnly are marks that are not emoji, replaced on buttons only.
	LabelOnly []string `json:"label_only,omitempty"`
	// PagingWords, when a button label holds one, mean the leading mark is a
	// page arrow and stays.
	PagingWords []string `json:"paging_words,omitempty"`
	// ID is the custom_emoji_id; empty until the pack is uploaded.
	ID string `json:"id"`
}

// Pack is the content of pack.json.
type Pack struct {
	// SetName is the uploaded sticker set; Order the keys in the set's order.
	SetName string   `json:"set_name"`
	Order   []string `json:"order"`
	Entries []Entry  `json:"emoji"`
}

//go:embed pack.json
var builtin []byte

var defaultPack = sync.OnceValue(func() Pack {
	p, err := Parse(builtin)
	if err != nil {
		return Pack{} // a broken file means no custom emoji; a test refuses it
	}
	return p
})

// Default is the pack built into the program. Do not change its entries.
func Default() Pack { return defaultPack() }

// Parse reads a pack file and refuses one with a missing or doubled key or
// emoji.
func Parse(raw []byte) (Pack, error) {
	var p Pack
	if err := json.Unmarshal(raw, &p); err != nil {
		return Pack{}, fmt.Errorf("emoji: %w", err)
	}
	seen := map[string]bool{}
	claimed := map[string]bool{}
	for _, e := range p.Entries {
		if e.Key == "" || e.Emoji == "" || seen["k"+e.Key] || seen["e"+e.Emoji] {
			return Pack{}, fmt.Errorf("emoji: bad or doubled entry %q", e.Key)
		}
		seen["k"+e.Key], seen["e"+e.Emoji] = true, true
		for _, plain := range append(append([]string{}, e.Replaces...), e.LabelOnly...) {
			base := strings.TrimSuffix(plain, "\ufe0f")
			if len([]rune(base)) != 1 || claimed[base] {
				return Pack{}, fmt.Errorf("emoji: %q of %q is not one unclaimed character", plain, e.Key)
			}
			claimed[base] = true
		}
	}
	return p, nil
}

// Load reads a pack file from disk.
func Load(path string) (Pack, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- an operator's own file
	if err != nil {
		return Pack{}, fmt.Errorf("emoji: %w", err)
	}
	return Parse(raw)
}

// Save writes the pack file, one entry per line, replacing it in one step.
func (p Pack) Save(path string) error {
	var b strings.Builder
	name, err := json.Marshal(p.SetName)
	if err != nil {
		return err
	}
	order, err := json.Marshal(append([]string{}, p.Order...))
	if err != nil {
		return err
	}
	fmt.Fprintf(&b, "{\n  \"set_name\": %s,\n  \"order\": %s,\n  \"emoji\": [\n", name, order)
	for i, e := range p.Entries {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		sep := ","
		if i == len(p.Entries)-1 {
			sep = ""
		}
		fmt.Fprintf(&b, "    %s%s\n", line, sep)
	}
	b.WriteString("  ]\n}\n")
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pack-*")
	if err != nil {
		return fmt.Errorf("emoji: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.WriteString(b.String())
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("emoji: %w", err)
	}
	return nil
}

// Item is one emoji ready to be written into a message.
type Item struct{ Key, Plain, ID string }

// HTML is the emoji for parse_mode HTML: the custom one with the plain emoji
// inside as fallback, or only the plain one while there is no id.
func (i Item) HTML() string {
	if i.ID == "" {
		return i.Plain
	}
	return `<tg-emoji emoji-id="` + html.EscapeString(i.ID) + `">` + i.Plain + `</tg-emoji>`
}

// Item returns the entry of a concept; an unknown key gives an empty Item.
func (p Pack) Item(key string) Item {
	for _, e := range p.Entries {
		if e.Key == key {
			return Item{Key: key, Plain: e.Emoji, ID: e.ID}
		}
	}
	return Item{Key: key}
}

// Emoji is Default().Item(key): Emoji("approved").HTML().
func Emoji(key string) Item { return Default().Item(key) }
