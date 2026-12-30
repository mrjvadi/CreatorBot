// Package emojilib is a bot's library of custom emoji: what its admins sent or
// added by a set link, search of Telegram's own emoji through the platform,
// the files a panel draws, and the helpers to put one into a message.
package emojilib

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kinds of custom emoji.
const (
	KindStatic   = "static"   // a WEBP picture
	KindAnimated = "animated" // a TGS (gzipped Lottie)
	KindVideo    = "video"    // a WEBM
)

// How an emoji got into the library.
const (
	FromMessage = "message"
	FromLink    = "link"
	FromPick    = "pick"
)

// MaxKept bounds one bot's library.
const MaxKept = 2000

// Errors a caller can tell apart.
var (
	ErrNotFound = errors.New("emojilib: no such emoji")
	ErrBadLink  = errors.New("emojilib: not a custom emoji set link")
	ErrNotEmoji = errors.New("emojilib: the set is not custom emoji")
	ErrFull     = errors.New("emojilib: the library is full")
	ErrKind     = errors.New("emojilib: the file is not an emoji picture")
	ErrTooLarge = errors.New("emojilib: the file is too large")
)

// Emoji is one custom emoji.
type Emoji struct {
	ID string `json:"id"`
	// Alt is the plain emoji shown where the custom one cannot be; a message
	// entity must wrap exactly it.
	Alt  string `json:"alt"`
	Set  string `json:"set"`
	Kind string `json:"kind"`
	// Repaint: Telegram draws it in the colour of the text around it.
	Repaint bool      `json:"repaint,omitempty"`
	Source  string    `json:"-"`
	AddedBy int64     `json:"-"`
	AddedAt time.Time `json:"-"`
}

var idRE = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

// ValidID reports whether s has the shape of a custom emoji id.
func ValidID(s string) bool {
	if !idRE.MatchString(s) {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// ValidAlt reports whether s is exactly one plain emoji: a single pictograph
// with its modifiers, a joined sequence, a flag or a keycap.
func ValidAlt(s string) bool {
	if s == "" || len(s) > 40 || !utf8.ValidString(s) {
		return false
	}
	rs := []rune(s)
	if isKeycap(rs) {
		return true
	}
	if isFlag(rs[0]) {
		return len(rs) == 2 && isFlag(rs[1])
	}
	bases, joined := 0, false
	for _, r := range rs {
		switch {
		case r == 0x200d:
			joined = true
		case isModifier(r):
		case isPictograph(r):
			if !joined {
				bases++
			}
			joined = false
		default:
			return false
		}
	}
	return bases == 1 && !joined
}

func isKeycap(rs []rune) bool {
	return len(rs) >= 2 && len(rs) <= 3 && rs[len(rs)-1] == 0x20e3 && strings.ContainsRune("0123456789#*", rs[0])
}

func isFlag(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func isModifier(r rune) bool {
	return r == 0xfe0f || r == 0xfe0e || r >= 0x1f3fb && r <= 0x1f3ff || r >= 0xe0020 && r <= 0xe007f
}

func isPictograph(r rune) bool {
	switch {
	case r >= 0x1f000 && r <= 0x1faff, r >= 0x2190 && r <= 0x2bff:
		return true
	case r == 0xa9, r == 0xae, r == 0x203c, r == 0x2049, r == 0x2122, r == 0x2139, r == 0x3030, r == 0x303d, r == 0x3297, r == 0x3299:
		return true
	}
	return unicode.Is(unicode.So, r)
}
