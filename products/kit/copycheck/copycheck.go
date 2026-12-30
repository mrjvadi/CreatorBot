// Package copycheck is the automatic review of a bot's words,
// rules/22-bot-ux.md section 11.9, for every language. It knows nothing about
// Telegram or a product: it is given strings and keyboards. kit/bottext.Review
// feeds it a product's declaration, devstack/cmd/langguard the catalogues and
// the text still in Go code. It uses the standard library only.
package copycheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The rules, as a finding and an exception name them.
const (
	RuleLength        = "length"         // longer than Telegram or a button shows
	RuleTitleEmoji    = "title-emoji"    // a title starts with one emoji of the table
	RuleEmoji         = "emoji"          // emoji in a row, or inside running text
	RuleColors        = "colors"         // more than one coloured button
	RuleDanger        = "danger"         // a red button outside a confirmation
	RuleBareLabel     = "bare-label"     // "Yes", "Confirm", "تأیید": says nothing of what happens
	RulePhrase        = "phrase"         // "Are you sure", "نامعتبر", "Dear user", "می‌باشد"
	RuleLetters       = "letters"        // Arabic ي or ك in Persian
	RuleHalfSpace     = "half-space"     // "می " where Persian writes a half space
	RuleNoWayBack     = "no-way-back"    // a screen without a way back
	RulePersianDigits = "persian-digits" // "۵" where every bot writes "5"
	RuleException     = "exception"      // an exception without a reason, or unused
	RuleButtonName    = "button-name"    // a button named by its words, not by {btn_…}
)

// Finding is one breach, named by language and key.
type Finding struct{ Lang, Key, Rule, Detail string }

func (f Finding) String() string {
	return fmt.Sprintf("%s %s: %s %s", f.Lang, f.Key, f.Rule, f.Detail)
}

// Button is one button as it is shown.
type Button struct {
	Key, Label, Style string
	// Back returns: to the previous screen or the main menu.
	Back bool
}

// Screen is a message with its buttons.
type Screen struct {
	ID string
	// Confirm asks before money or something that cannot be undone.
	Confirm bool
	// Reply is the keyboard under the chat box; Start is the main menu. Neither
	// needs a way back.
	Reply, Start bool
	Rows         [][]Button
}

// Limits of section 11.
const (
	maxMessage = 4096
	labelAlone = 28
	labelPair  = 16
)

var (
	anyTag  = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	title   = regexp.MustCompile(`^\s*<b>(.*?)</b>\s*(\n|$)`)
	noSpace = regexp.MustCompile(`(^|[^\p{L}])ن?می \p{Arabic}`)
)

// What no message says, and what no button is labelled on its own.
// "Cancel" («انصراف») is not here: beside a clear action it is the way out.
const (
	phrases = "آیا مطمئن|نامعتبر|کاربر گرامی|می‌باشد|می باشد|میباشد|are you sure|invalid|dear user"
	bare    = "بله|خیر|تأیید|تایید|ادامه|yes|no|ok|submit|confirm|continue"
)

// The icons of section 4 and the marks that are not menu icons.
const table = "🏠❓↩🔄💰📋📄🛍💳🤖🔁🧾📤♻📣➕⏸▶🗑🌐🗂📁🔒📊👥🛡⚙💾⏱🔢🔑📅🖼📎✏📥🔍👁✍📦🕘🔘🧩🧰🗄📜✉🚫👤📌🔗📈💬🆕🔥⭐👋🌍⬆⬇👍👎✅⚠⌛◀"

// digits are the Persian and Arabic ones, which no bot writes in any language.
const digits = "۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩"

// inText are the only marks allowed inside running text.
const inText = "🟢🟡🟠🔴⚪✅⚠"

func emoji(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF,
		r >= 0x23E9 && r <= 0x23FA:
		return true
	}
	return r == 0x231B || r == 0x21A9 || r == 0x21AA || r == 0x25B6 || r == 0x25C0
}

// joiner is a rune that belongs to the emoji before it.
func joiner(r rune) bool { return r == 0xFE0F || r == 0x200D || r >= 0x1F3FB && r <= 0x1F3FF }

// Text reviews one message, or a label, in lang. src is the source with its
// markup and named values.
func Text(lang, key, src string) []Finding {
	c := checker{lang: lang, key: key}
	visible := anyTag.ReplaceAllString(src, "")
	if n := utf8.RuneCountInString(visible); n > maxMessage {
		c.add(RuleLength, fmt.Sprint(n))
	}
	if m := title.FindStringSubmatch(src); m != nil {
		first, _ := utf8.DecodeRuneInString(anyTag.ReplaceAllString(m[1], ""))
		if !strings.ContainsRune(table, first) {
			c.add(RuleTitleEmoji, m[1])
		}
	}
	c.emoji(visible)
	lower := strings.ToLower(visible)
	for _, p := range strings.Split(phrases, "|") {
		if strings.Contains(lower, p) {
			c.add(RulePhrase, p)
		}
	}
	if i := strings.IndexAny(visible, digits); i >= 0 {
		c.add(RulePersianDigits, excerpt(visible, i))
	}
	if lang == "fa" {
		c.persian(visible)
	}
	return c.found
}

type checker struct {
	lang, key string
	found     []Finding
}

func (c *checker) add(rule, detail string) {
	c.found = append(c.found, Finding{c.lang, c.key, rule, detail})
}

// emoji allows one at the start (a title, a label) if the table has it, and the
// status marks anywhere.
func (c *checker) emoji(visible string) {
	start := strings.TrimLeftFunc(visible, unicode.IsSpace)
	previous := false
	var joined bool
	for i, r := range start {
		if joiner(r) {
			joined = joined || r == 0x200D
			continue
		}
		if !emoji(r) {
			previous, joined = false, false
			continue
		}
		switch {
		case joined:
			joined = false
		case previous:
			c.add(RuleEmoji, "in a row: "+string(r))
		case i == 0 && !strings.ContainsRune(table+inText, r):
			c.add(RuleTitleEmoji, string(r)+" is not in the table")
		case i > 0 && !strings.ContainsRune(inText, r):
			c.add(RuleEmoji, "inside the text: "+string(r))
		}
		previous = true
	}
}

func (c *checker) persian(visible string) {
	if i := strings.IndexAny(visible, "يك"); i >= 0 {
		r, _ := utf8.DecodeRuneInString(visible[i:])
		c.add(RuleLetters, string(r))
	}
	if m := noSpace.FindString(visible); m != "" {
		c.add(RuleHalfSpace, strings.TrimSpace(m))
	}
}

func excerpt(s string, at int) string {
	r := []rune(s[at:])
	return string(r[:min(len(r), 12)])
}

// Words is a button's label without the emoji before it, as a text names the
// button.
func Words(label string) string {
	return strings.TrimLeftFunc(label, func(r rune) bool { return emoji(r) || joiner(r) || unicode.IsSpace(r) })
}

// Quotes finds a text that writes a button's label out: the owner may rename
// the button, so the text takes it as a value instead.
func Quotes(lang, key, src string, labels []string) []Finding {
	c := checker{lang: lang, key: key}
	for _, label := range labels {
		w := Words(label)
		if w == "" {
			continue
		}
		for _, quoted := range []string{"«" + w + "»", "“" + w + "”", `"` + w + `"`, "دکمهٔ " + w} {
			if strings.Contains(src, quoted) {
				c.add(RuleButtonName, quoted)
				break
			}
		}
	}
	return c.found
}

// Keyboard reviews one screen's buttons in lang.
func Keyboard(lang string, s Screen) []Finding {
	var out []Finding
	colored, buttons, back := 0, 0, false
	for _, row := range s.Rows {
		limit := labelAlone
		if len(row) > 1 {
			limit = labelPair
		}
		for _, b := range row {
			buttons++
			back = back || b.Back
			if b.Style != "" {
				colored++
			}
			out = append(out, button(lang, s, b, limit)...)
		}
	}
	c := checker{lang: lang, key: s.ID}
	if colored > 1 {
		c.add(RuleColors, fmt.Sprintf("%d coloured buttons", colored))
	}
	if buttons > 0 && !back && !s.Reply && !s.Start {
		c.add(RuleNoWayBack, "screen "+s.ID)
	}
	return append(out, c.found...)
}

func button(lang string, s Screen, b Button, limit int) []Finding {
	c := checker{lang: lang, key: b.Key, found: Text(lang, b.Key, b.Label)}
	if n := labelLength(b.Label); n > limit {
		c.add(RuleLength, fmt.Sprintf("%q is %d, at most %d", b.Label, n, limit))
	}
	words := strings.ToLower(strings.TrimFunc(b.Label, func(r rune) bool { return !unicode.IsLetter(r) }))
	if slices.Contains(strings.Split(bare, "|"), words) {
		c.add(RuleBareLabel, b.Label)
	}
	if b.Style == "danger" && !s.Confirm {
		c.add(RuleDanger, "screen "+s.ID)
	}
	return c.found
}

func labelLength(s string) int {
	n := 0
	for _, r := range s {
		if !joiner(r) {
			n++
		}
	}
	return n
}

// Spoken reports whether a catalogue key holds words the bot says: the panel's
// sample values and a button's former labels are not.
func Spoken(key string) bool {
	return !strings.HasPrefix(key, "var.") && !strings.HasSuffix(key, ".was")
}

// Exception lets one rule pass for one key in one language, saying why.
type Exception struct{ Lang, Key, Rule, Reason string }

// ParseExceptions reads "lang key rule reason…" rows; # starts a comment. A
// product keeps them in copy-exceptions.txt beside its catalogues.
func ParseExceptions(file string) []Exception {
	var out []Exception
	for _, row := range strings.Split(file, "\n") {
		f := strings.Fields(row)
		if len(f) < 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		out = append(out, Exception{f[0], f[1], f[2], strings.Join(f[3:], " ")})
	}
	return out
}

// Except drops the findings an exception with a reason covers, and adds one for
// every exception that lacks a reason or covers nothing.
func Except(found []Finding, exceptions []Exception) []Finding {
	used := make([]bool, len(exceptions))
	var out []Finding
	for _, f := range found {
		i := slices.IndexFunc(exceptions, func(e Exception) bool {
			return e.Reason != "" && e.Lang == f.Lang && e.Key == f.Key && e.Rule == f.Rule
		})
		if i < 0 {
			out = append(out, f)
			continue
		}
		used[i] = true
	}
	for i, e := range exceptions {
		switch {
		case e.Reason == "":
			out = append(out, Finding{e.Lang, e.Key, RuleException, e.Rule + " has no written reason"})
		case !used[i]:
			out = append(out, Finding{e.Lang, e.Key, RuleException, e.Rule + " is not needed any more"})
		}
	}
	return out
}
