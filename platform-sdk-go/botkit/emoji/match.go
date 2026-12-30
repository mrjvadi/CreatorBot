package emoji

import (
	"strings"
	"unicode/utf8"
)

const (
	vsText  = '\ufe0e'
	vsEmoji = '\ufe0f'
	zwj     = '\u200d'
	keycap  = '\u20e3'
)

// mark is what one plain character becomes.
type mark struct {
	id        string
	textNeeds bool // in text, only with U+FE0F after it
	labelOnly bool
	paging    []string
}

// marks indexes the uploaded entries by their plain character.
func (p Pack) marks() map[rune]mark {
	m := map[rune]mark{}
	for _, e := range p.Entries {
		if e.ID == "" {
			continue
		}
		add := func(plain string, labelOnly bool) {
			r, _ := utf8.DecodeRuneInString(plain)
			m[r] = mark{id: e.ID, textNeeds: strings.ContainsRune(plain, vsEmoji), labelOnly: labelOnly, paging: e.PagingWords}
		}
		for _, plain := range e.Replaces {
			add(plain, false)
		}
		for _, plain := range e.LabelOnly {
			add(plain, true)
		}
	}
	return m
}

// at reads the emoji starting at s: the mark and how many bytes it is, its
// variation selector included. A character that is part of a longer emoji (a
// joined sequence, a skin tone, a keycap) or is asked to look like text is not
// a match. vs reports whether U+FE0F followed.
func at(marks map[rune]mark, s string) (m mark, size int, vs, ok bool) {
	r, size := utf8.DecodeRuneInString(s)
	if m, ok = marks[r]; !ok {
		return mark{}, size, false, false
	}
	next, n := utf8.DecodeRuneInString(s[size:])
	switch next {
	case vsText:
		return mark{}, size, false, false
	case vsEmoji:
		size, vs = size+n, true
		next, _ = utf8.DecodeRuneInString(s[size:])
	}
	if next == zwj || next == keycap || next >= 0x1F3FB && next <= 0x1F3FF {
		return mark{}, size, false, false
	}
	return m, size, vs, true
}
