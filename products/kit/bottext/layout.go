package bottext

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// What an owner arranged is kept beside the texts, under keys no declaration
// can have, so one save carries texts and keyboards and a release without
// layouts never sees them.
const (
	layoutPrefix = "~layout." // + screen id; the same in every language
	ownPrefix    = "~own."    // + id; what an own button does
	stylePrefix  = "~style."  // + button key; its colour
	labelPrefix  = "~label."  // + id; per language
	textPrefix   = "~text."   // + id; per language
	iconPrefix   = "~icon."   // + button key; the custom emoji before its label
)

// The items of a layout row besides product button keys.
const (
	ownMark  = "~"     // + id of an own button
	dataItem = "@data" // the block of rows the product builds from its data
)

// CallbackPrefix starts the callback data of an own button.
const CallbackPrefix = "cb:"

// Telegram's limits on a keyboard, and ours on own buttons.
const (
	MaxRowInline = 8
	MaxRowReply  = 12
	MaxKeys      = 100
	MaxOwn       = 50
	// maxOwnKept counts removed ones too: they stay for old messages.
	maxOwnKept = 300
)

// The kinds of an own button.
const (
	OwnLink   = "link"   // opens an https or tg address
	OwnScreen = "screen" // opens a screen of the bot
	OwnText   = "text"   // answers with a message the owner wrote
)

// styleNone takes a declared colour away.
const styleNone = "none"

var ownIDRE = regexp.MustCompile(`^[a-z0-9]{4,16}$`)

// Layout is one screen's keyboard as an owner arranged it.
type Layout struct {
	Rows [][]string `json:"rows"`
	// Off are the product buttons taken off this screen. A button in neither is
	// new to the owner and still appears.
	Off []string `json:"off"`
}

// OwnButton is a button an owner added.
type OwnButton struct {
	Kind   string `json:"kind"`
	URL    string `json:"url,omitempty"`
	Screen string `json:"screen,omitempty"`
	Style  string `json:"style,omitempty"`
	// Icon is the custom emoji id shown before its label.
	Icon string `json:"icon,omitempty"`
	// Removed keeps it out of keyboards; old messages still work.
	Removed bool `json:"removed,omitempty"`
}

// common reports a key that is not per language.
func common(key string) bool {
	return strings.HasPrefix(key, layoutPrefix) || strings.HasPrefix(key, ownPrefix) || strings.HasPrefix(key, stylePrefix) ||
		strings.HasPrefix(key, iconPrefix)
}

// scoped are the overrides a language works with, under their bare keys: its
// own and those common to all.
func scoped(code string, all map[string]Override) map[string]Override {
	out := only(code, all)
	for key, o := range all {
		if common(key) {
			out[key] = o
		}
	}
	return out
}

// rowKey is the stored key of a bare key.
func rowKey(code, key string) string {
	if common(key) {
		return key
	}
	return storeKey(code, key)
}

func decode[T any](o Override) (T, bool) {
	var v T
	if o.Value == nil || json.Unmarshal([]byte(*o.Value), &v) != nil {
		return v, false
	}
	return v, true
}

func encode(v any) *string {
	b, err := json.Marshal(v)
	if err != nil {
		return nil // strings and booleans only: it cannot fail
	}
	s := string(b)
	return &s
}

// declaredLayout is a screen's own rows as a layout.
func declaredLayout(s Screen) Layout {
	l := Layout{Rows: [][]string{}, Off: []string{}}
	for _, row := range s.Rows {
		var items []string
		for _, btn := range row {
			switch {
			case !btn.Data:
				items = append(items, btn.Key)
			case !slices.ContainsFunc(l.Rows, hasData) && !slices.Contains(items, dataItem):
				items = append(items, dataItem)
			}
		}
		if len(items) > 0 {
			l.Rows = append(l.Rows, items)
		}
	}
	return l
}

func hasData(row []string) bool { return slices.Contains(row, dataItem) }

// cell is a button on its way into a keyboard. key is empty for a row the
// product builds from data.
type cell[T any] struct {
	key          string
	back, locked bool
	v            T
}

// arrange puts the buttons a product built into the owner's layout. A button
// the layout does not know is added before the way back, so a new release's
// button is never lost; one the layout names and the product did not build is
// skipped.
func arrange[T any](lay Layout, built [][]cell[T], own func(id string) (cell[T], bool)) [][]cell[T] {
	keyed, data, lists := split(built, lay.Rows)
	used := map[string]bool{}
	var out [][]cell[T]
	var row []cell[T]
	flush := func() {
		if len(row) > 0 {
			out = append(out, row)
		}
		row = nil
	}
	placedData := false
	take := func(id string) {
		if id, ok := strings.CutPrefix(id, ownMark); ok {
			if c, ok := own(id); ok {
				row = append(row, c)
			}
			return
		}
		if rows, ok := lists[id]; ok {
			flush()
			out = append(out, rows...)
			delete(lists, id)
			return
		}
		c, ok := keyed[id]
		if ok && !used[id] && (c.locked || !slices.Contains(lay.Off, id)) {
			used[id] = true
			row = append(row, c)
		}
	}
	for _, items := range lay.Rows {
		for _, id := range items {
			if id == dataItem {
				flush()
				out, placedData = append(out, data...), true
				continue
			}
			take(id)
		}
		flush()
	}
	out = addNew(out, built, keyed, used, lay.Off)
	if !placedData {
		out = append(slices.Clone(data), out...)
	}
	return out
}

// split tells the keyed buttons of a built keyboard from its data rows. A key
// used twice is a list; one the layout names moves as a block of its own.
func split[T any](built [][]cell[T], layout [][]string) (keyed map[string]cell[T], data [][]cell[T], lists map[string][][]cell[T]) {
	count := map[string]int{}
	for _, row := range built {
		for _, c := range row {
			count[c.key]++
		}
	}
	keyed, lists = map[string]cell[T]{}, map[string][][]cell[T]{}
	named := func(key string) bool {
		return slices.ContainsFunc(layout, func(row []string) bool { return slices.Contains(row, key) })
	}
	for _, row := range built {
		var rest, listed []cell[T]
		list := ""
		for _, c := range row {
			switch {
			case c.key != "" && count[c.key] > 1 && named(c.key):
				list, listed = c.key, append(listed, c)
			case c.key == "" || count[c.key] > 1:
				rest = append(rest, c)
			default:
				keyed[c.key] = c
			}
		}
		if len(listed) > 0 {
			lists[list] = append(lists[list], listed)
		}
		if len(rest) > 0 {
			data = append(data, rest)
		}
	}
	return keyed, data, lists
}

func addNew[T any](out, built [][]cell[T], keyed map[string]cell[T], used map[string]bool, off []string) [][]cell[T] {
	var fresh [][]cell[T]
	for _, row := range built {
		var kept []cell[T]
		for _, c := range row {
			_, ok := keyed[c.key]
			if ok && !used[c.key] && (c.locked || !slices.Contains(off, c.key)) {
				kept = append(kept, c)
			}
		}
		if len(kept) > 0 {
			fresh = append(fresh, kept)
		}
	}
	at := len(out)
	for at > 0 && !slices.ContainsFunc(out[at-1], func(c cell[T]) bool { return !c.back }) {
		at--
	}
	return slices.Insert(out, at, fresh...)
}

func values[T any](rows [][]cell[T]) [][]T {
	out := make([][]T, 0, len(rows))
	for _, row := range rows {
		line := make([]T, len(row))
		for i, c := range row {
			line[i] = c.v
		}
		out = append(out, line)
	}
	return out
}
