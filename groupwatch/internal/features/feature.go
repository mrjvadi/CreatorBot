package features

import (
	"hash/fnv"
	"strings"
	"time"
)

// Message is the raw input. Text is read once by Extract and dropped.
type Message struct {
	Sender      int64
	At          time.Time
	ReplyToUser int64 // 0 when the message replies to nobody
	IsForward   bool
	HasURL      bool // a url/text_link entity the Bot API reported
	Media       bool // photo, video, audio, document, voice, animation
	Sticker     bool
	Text        string // text or caption
}

// MaxTokenHashes bounds the distinct-token hashes kept per message.
const MaxTokenHashes = 32

// MinDupWords is how many words a message needs before a repeat of it counts
// as a duplicate ("سلام" said twice is conversation, not spam).
const MinDupWords = 3

// Feature is everything the watcher keeps about one message. It has no text
// field on purpose: only counts and one-way hashes (see TestFeatureHoldsNoText).
type Feature struct {
	Sender      int64
	At          time.Time
	ReplyToUser int64
	IsForward   bool
	HasLink     bool
	MediaOnly   bool // sticker or media with no words
	Words       int  // words that are not numbers or emoji, length >= 2
	Useful      int  // of those, not stop words
	TokenHashes []uint64
	TextHash    uint64 // 64-bit hash of the normalised text; 0 when there is none
}

// Extract computes the Feature of a message.
func Extract(m Message) Feature {
	norm := Normalize(m.Text)
	f := Feature{
		Sender: m.Sender, At: m.At, ReplyToUser: m.ReplyToUser,
		IsForward: m.IsForward,
		HasLink:   m.HasURL || hasLink(norm),
	}
	seen := map[uint64]struct{}{}
	for _, t := range Tokenize(norm) {
		if t.Numeric {
			continue
		}
		f.Words++
		if !t.Useful {
			continue
		}
		f.Useful++
		h := hash64(t.Text)
		if _, dup := seen[h]; !dup && len(f.TokenHashes) < MaxTokenHashes {
			seen[h] = struct{}{}
			f.TokenHashes = append(f.TokenHashes, h)
		}
	}
	f.MediaOnly = (m.Sticker || m.Media) && f.Words == 0
	if joined := strings.Join(strings.Fields(norm), " "); joined != "" {
		f.TextHash = hash64(joined)
	}
	return f
}

func hasLink(norm string) bool {
	for _, marker := range []string{"http://", "https://", "t.me/", "telegram.me/", "www."} {
		if strings.Contains(norm, marker) {
			return true
		}
	}
	return false
}

func hash64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}
