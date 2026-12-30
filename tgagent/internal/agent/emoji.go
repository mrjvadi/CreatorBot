package agent

// The custom emoji searches. Only user accounts may call them (bots cannot),
// and they answer public identifiers only: set names and custom emoji ids.

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/tg"
	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

type emojiSetsIn struct {
	Query string `json:"query" jsonschema:"words to look for"`
}

type customEmojiIn struct {
	Emoticon string `json:"emoticon" jsonschema:"one plain emoji"`
}

type featuredEmojiIn struct{}

func emojiQuery(q string) (string, error) {
	q = strings.TrimSpace(q)
	if q == "" || utf8.RuneCountInString(q) > emojiv1.MaxQuery {
		return "", toolerr.New(toolerr.InvalidInput, "the query must be 1..%d characters", emojiv1.MaxQuery)
	}
	return q, nil
}

func toolSearchEmojiSets(ctx context.Context, a *Agent, in emojiSetsIn) (any, error) {
	q, err := emojiQuery(in.Query)
	if err != nil {
		return nil, err
	}
	var found tg.MessagesFoundStickerSetsClass
	err = a.do(ctx, func() (e error) {
		found, e = a.cfg.RPC.MessagesSearchEmojiStickerSets(ctx, &tg.MessagesSearchEmojiStickerSetsRequest{Q: q})
		return
	})
	if err != nil {
		return nil, err
	}
	reply := emojiv1.SearchReply{Sets: []emojiv1.Set{}, IDs: []string{}}
	if f, ok := found.(*tg.MessagesFoundStickerSets); ok {
		reply.Sets = emojiSets(f.Sets)
	}
	return reply, nil
}

func toolSearchCustomEmoji(ctx context.Context, a *Agent, in customEmojiIn) (any, error) {
	q, err := emojiQuery(in.Emoticon)
	if err != nil {
		return nil, err
	}
	var found tg.EmojiListClass
	err = a.do(ctx, func() (e error) {
		found, e = a.cfg.RPC.MessagesSearchCustomEmoji(ctx, &tg.MessagesSearchCustomEmojiRequest{Emoticon: q})
		return
	})
	if err != nil {
		return nil, err
	}
	reply := emojiv1.SearchReply{Sets: []emojiv1.Set{}, IDs: []string{}}
	if list, ok := found.(*tg.EmojiList); ok {
		for _, id := range list.DocumentID {
			if len(reply.IDs) == emojiv1.MaxIDs {
				break
			}
			reply.IDs = append(reply.IDs, strconv.FormatInt(id, 10))
		}
	}
	return reply, nil
}

func toolFeaturedEmojiSets(ctx context.Context, a *Agent, _ featuredEmojiIn) (any, error) {
	var found tg.MessagesFeaturedStickersClass
	err := a.do(ctx, func() (e error) { found, e = a.cfg.RPC.MessagesGetFeaturedEmojiStickers(ctx, 0); return })
	if err != nil {
		return nil, err
	}
	reply := emojiv1.SearchReply{Sets: []emojiv1.Set{}, IDs: []string{}}
	if f, ok := found.(*tg.MessagesFeaturedStickers); ok {
		reply.Sets = emojiSets(f.Sets)
	}
	return reply, nil
}

// emojiSets keeps the custom emoji sets, at most MaxSets.
func emojiSets(in []tg.StickerSetCoveredClass) []emojiv1.Set {
	out := []emojiv1.Set{}
	for _, c := range in {
		set := c.GetSet()
		if !set.Emojis || len(out) == emojiv1.MaxSets {
			continue
		}
		out = append(out, emojiv1.Set{Name: set.ShortName, Title: set.Title, Count: set.Count, Cover: coverOf(c)})
	}
	return out
}

// coverOf is the custom emoji shown for a set, "" when Telegram named none.
func coverOf(c tg.StickerSetCoveredClass) string {
	set := c.GetSet()
	if id, ok := set.GetThumbDocumentID(); ok {
		return strconv.FormatInt(id, 10)
	}
	var docs []tg.DocumentClass
	switch s := c.(type) {
	case *tg.StickerSetCovered:
		docs = []tg.DocumentClass{s.Cover}
	case *tg.StickerSetMultiCovered:
		docs = s.Covers
	case *tg.StickerSetFullCovered:
		docs = s.Documents
	}
	for _, d := range docs {
		if doc, ok := d.(*tg.Document); ok {
			return strconv.FormatInt(doc.ID, 10)
		}
	}
	return ""
}
