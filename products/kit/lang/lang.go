package lang

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
)

// The base languages. Persian is what a bot speaks when nothing says otherwise,
// and what every declaration in Go code is written in; English is asked first
// when a translation is missing.
const (
	Default  = "fa"
	fallback = "en"
)

// Calendars.
const (
	Persian   = "persian"
	Gregorian = "gregorian"
)

// Lang describes one language: the "meta" object of its file in locales/.
type Lang struct {
	Code   string `json:"code"`
	Name   string `json:"name"` // in the language itself
	Dir    string `json:"dir"`  // "rtl" or "ltr"
	Locale string `json:"locale"`
	// Calendar is Persian or Gregorian.
	Calendar string `json:"calendar"`
	// Digits are the ten digits from zero; empty: Latin.
	Digits string `json:"digits"`
	// Group separates thousands, Decimal marks the fraction.
	Group   string `json:"group"`
	Decimal string `json:"decimal"`
	// Complete says every key must be translated; the completeness test holds
	// such a language to it.
	Complete bool `json:"complete"`
}

// message is one catalogue entry: one form, or the CLDR plural forms of
// "count" ("zero", "one", "two", "few", "many", "other").
type message struct {
	text  string
	forms map[string]string
}

func (m *message) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &m.text) == nil {
		return nil
	}
	if err := json.Unmarshal(b, &m.forms); err != nil {
		return err
	}
	if m.forms["other"] == "" {
		return fmt.Errorf(`a plural message needs the form "other"`)
	}
	return nil
}

type file struct {
	Meta     *Lang              `json:"meta"`
	Messages map[string]message `json:"messages"`
}

//go:embed locales/*.json
var kitFiles embed.FS

// Bundle is the languages and catalogues of one program: the kit's own plus the
// product's. It does not change after New and is safe for concurrent use.
type Bundle struct {
	langs    map[string]Lang
	messages map[string]map[string]message // language -> key
	log      *slog.Logger
	logged   sync.Map // language+key already reported
}

// New reads the kit's catalogues and then every *.json file of sources, named
// after its language ("fa.json"). A language exists when one file declares its
// meta; a key may be declared once. log may be nil.
func New(log *slog.Logger, sources ...fs.FS) (*Bundle, error) {
	if log == nil {
		log = slog.Default()
	}
	b := &Bundle{langs: map[string]Lang{}, messages: map[string]map[string]message{}, log: log}
	for _, src := range append([]fs.FS{kitFiles}, sources...) {
		if err := b.read(src); err != nil {
			return nil, err
		}
	}
	for code := range b.messages {
		if _, ok := b.langs[code]; !ok {
			return nil, fmt.Errorf("lang: %s.json: no file declares the meta of %q", code, code)
		}
	}
	return b, nil
}

func (b *Bundle) read(src fs.FS) error {
	return fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(name) != ".json" {
			return err
		}
		raw, err := fs.ReadFile(src, name)
		if err != nil {
			return fmt.Errorf("lang: %s: %w", name, err)
		}
		var f file
		if err := json.Unmarshal(raw, &f); err != nil {
			return fmt.Errorf("lang: %s: %w", name, err)
		}
		return b.add(strings.TrimSuffix(path.Base(name), ".json"), name, f)
	})
}

func (b *Bundle) add(code, name string, f file) error {
	if m := f.Meta; m != nil {
		if _, ok := b.langs[code]; ok || m.Code != code {
			return fmt.Errorf("lang: %s: meta declared twice or for another code", name)
		}
		if n := len([]rune(m.Digits)); n != 0 && n != 10 || m.Name == "" || m.Dir != "rtl" && m.Dir != "ltr" {
			return fmt.Errorf("lang: %s: meta needs a name, a direction and no or ten digits", name)
		}
		b.langs[code] = *m
	}
	if b.messages[code] == nil {
		b.messages[code] = map[string]message{}
	}
	for key, msg := range f.Messages {
		if _, ok := b.messages[code][key]; ok {
			return fmt.Errorf("lang: %s: key %q is already declared", name, key)
		}
		b.messages[code][key] = msg
	}
	return nil
}

var kit = sync.OnceValue(func() *Bundle { //nolint:gochecknoglobals // the embedded files never change
	b, err := New(nil)
	if err != nil {
		panic(err) // the embedded files are wrong: every test of the package fails
	}
	return b
})

// Kit is the bundle of the kit's own catalogues.
func Kit() *Bundle { return kit() }

// Languages lists the languages, the base ones first.
func (b *Bundle) Languages() []Lang {
	rank := func(code string) int {
		switch code {
		case Default:
			return 0
		case fallback:
			return 1
		}
		return 2
	}
	return slices.SortedFunc(maps.Values(b.langs), func(x, y Lang) int {
		if d := rank(x.Code) - rank(y.Code); d != 0 {
			return d
		}
		return strings.Compare(x.Code, y.Code)
	})
}

// Lang is the description of code.
func (b *Bundle) Lang(code string) (Lang, bool) {
	l, ok := b.langs[code]
	return l, ok
}

// Has reports whether code is a language of the bundle.
func (b *Bundle) Has(code string) bool {
	_, ok := b.langs[code]
	return ok
}

// find is the message of key in code, else in English, else in Persian. A
// translation that is missing is logged once.
func (b *Bundle) find(code, key string) (message, bool) {
	for _, c := range []string{code, fallback, Default} {
		if m, ok := b.messages[c][key]; ok {
			if c != code {
				b.missing(code, key, c)
			}
			return m, true
		}
	}
	return message{}, false
}

func (b *Bundle) missing(code, key, used string) {
	if _, seen := b.logged.LoadOrStore(code+"\x00"+key, true); !seen {
		b.log.Warn("translation missing", "lang", code, "key", key, "used", used)
	}
}

// Find is the unfilled text of key in code with the fallback order; false when
// no language has it.
func (b *Bundle) Find(code, key string) (string, bool) {
	m, ok := b.find(code, key)
	if !ok {
		return "", false
	}
	if m.forms != nil {
		return m.forms["other"], true
	}
	return m.text, true
}

// All is the text of key in every language that has it, for recognising what a
// user sent (a label of an old keyboard).
func (b *Bundle) All(key string) []string {
	var out []string
	for _, l := range b.Languages() {
		if m, ok := b.messages[l.Code][key]; ok && m.forms == nil {
			out = append(out, m.text)
		}
	}
	return out
}

type ctxKey struct{}

// With says which language the work under ctx speaks.
func With(ctx context.Context, code string) context.Context {
	return context.WithValue(ctx, ctxKey{}, code)
}

// From is the language With put there.
func From(ctx context.Context) (string, bool) {
	code, ok := ctx.Value(ctxKey{}).(string)
	return code, ok && code != ""
}

// Own is key in code itself, without fallback.
func (b *Bundle) Own(code, key string) (string, bool) {
	m, ok := b.messages[code][key]
	if m.forms != nil {
		return m.forms["other"], ok
	}
	return m.text, ok
}
