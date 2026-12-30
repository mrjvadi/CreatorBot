package posterv1

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

// Entity is one formatted span, offsets in UTF-16 units.
type Entity struct {
	Type          string `json:"type"`
	Offset        int    `json:"offset"`
	Length        int    `json:"length"`
	URL           string `json:"url,omitempty"`
	Language      string `json:"language,omitempty"`
	CustomEmojiID string `json:"custom_emoji_id,omitempty"`
}

// CustomEmojiType is the entity type of a custom emoji.
const CustomEmojiType = "custom_emoji"

// Button is one link button.
type Button struct {
	Text        string `json:"text"`
	URL         string `json:"url"`
	Style       string `json:"style,omitempty"`
	IconEmojiID string `json:"icon_custom_emoji_id,omitempty"`
}

// Media names a file already sent with SubjMedia.
type Media struct {
	// ID is the SHA-256 of the file, in hex.
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// The kinds a helper can upload.
const (
	KindPhoto     = "photo"
	KindVideo     = "video"
	KindAnimation = "animation"
	KindDocument  = "document"
)

// ValidKind reports whether a helper takes this kind of file.
func ValidKind(k string) bool {
	return k == KindPhoto || k == KindVideo || k == KindAnimation || k == KindDocument
}

// Content is what a post says: text, or a file with a caption.
type Content struct {
	Text     string     `json:"text,omitempty"`
	Entities []Entity   `json:"entities,omitempty"`
	Buttons  [][]Button `json:"buttons,omitempty"`
	Media    *Media     `json:"media,omitempty"`
}

// HasCustomEmoji reports whether the post uses custom emoji, in text or buttons.
func (c Content) HasCustomEmoji() bool {
	for _, e := range c.Entities {
		if e.Type == CustomEmojiType {
			return true
		}
	}
	for _, row := range c.Buttons {
		for _, b := range row {
			if b.IconEmojiID != "" {
				return true
			}
		}
	}
	return false
}

// Validate bounds the content; it is also what Telegram would refuse.
func (c Content) Validate() error {
	n := len(utf16.Encode([]rune(c.Text)))
	limit := MaxText
	if c.Media != nil {
		limit = MaxCaption
		if !ValidKind(c.Media.Kind) || !ValidMediaID(c.Media.ID) {
			return fmt.Errorf("posterv1: unknown kind of file or bad file id")
		}
	}
	switch {
	case n > limit:
		return fmt.Errorf("posterv1: text is longer than %d", limit)
	case c.Media == nil && strings.TrimSpace(c.Text) == "":
		return fmt.Errorf("posterv1: text or a file is required")
	}
	for _, e := range c.Entities {
		if err := validEntity(e, n); err != nil {
			return err
		}
	}
	return validButtons(c.Buttons)
}

var entityTypes = map[string]bool{"bold": true, "italic": true, "underline": true, "strikethrough": true,
	"spoiler": true, "code": true, "pre": true, "text_link": true, "blockquote": true,
	"expandable_blockquote": true, CustomEmojiType: true, "url": true, "mention": true, "hashtag": true,
	"cashtag": true, "bot_command": true, "email": true, "phone_number": true}

func validEntity(e Entity, n int) error {
	switch {
	case !entityTypes[e.Type] || e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > n:
		return fmt.Errorf("posterv1: bad formatting span")
	case e.Type == CustomEmojiType && e.CustomEmojiID == "":
		return fmt.Errorf("posterv1: custom emoji without an id")
	case e.Type == "text_link" && !LinkOK(e.URL):
		return fmt.Errorf("posterv1: bad link")
	}
	return nil
}

// LinkOK reports whether a URL may be put on a button or a text link.
func LinkOK(u string) bool {
	return len(u) <= 2048 && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "tg://"))
}

func validButtons(rows [][]Button) error {
	if len(rows) > MaxRows {
		return fmt.Errorf("posterv1: too many button rows")
	}
	for _, row := range rows {
		if len(row) == 0 || len(row) > MaxRowButtons {
			return fmt.Errorf("posterv1: a row has 1 to %d buttons", MaxRowButtons)
		}
		for _, b := range row {
			if strings.TrimSpace(b.Text) == "" || len(b.Text) > MaxButtonText*4 || !LinkOK(b.URL) {
				return fmt.Errorf("posterv1: a button needs a short text and a link")
			}
			if b.Style != "" && b.Style != "primary" && b.Style != "success" && b.Style != "danger" {
				return fmt.Errorf("posterv1: unknown button style")
			}
		}
	}
	return nil
}

// ValidMediaID reports whether s is a lower-case SHA-256 in hex.
func ValidMediaID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
