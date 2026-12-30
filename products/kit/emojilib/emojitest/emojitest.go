// Package emojitest is what a product's test needs to see its bot keep custom
// emoji: a Telegram that knows every id, and a library over memory.
package emojitest

import (
	"context"
	"io"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/tgfiles"
)

type knowsAll struct{}

func (knowsAll) CustomEmojiStickers(_ context.Context, ids []string) ([]tgfiles.Sticker, error) {
	out := make([]tgfiles.Sticker, 0, len(ids))
	for _, id := range ids {
		out = append(out, tgfiles.Sticker{Type: "custom_emoji", CustomEmojiID: id, Emoji: "⭐"})
	}
	return out, nil
}

func (knowsAll) StickerSet(context.Context, string) (tgfiles.StickerSet, error) {
	return tgfiles.StickerSet{}, nil
}

func (knowsAll) Download(context.Context, string, int64) ([]byte, error) { return nil, io.EOF }

// Library is a library whose emoji stay in the returned store.
func Library(t testing.TB) (*emojilib.Library, *emojilib.MemStore) {
	t.Helper()
	kept := &emojilib.MemStore{}
	lib, err := emojilib.New(emojilib.Options{Store: kept, Telegram: knowsAll{}})
	if err != nil {
		t.Fatal(err)
	}
	return lib, kept
}

// Send is a private message of one custom emoji from a person.
func Send(from int64, id string) tg.Update {
	return tg.Update{Message: &tg.Message{From: &tg.User{ID: from}, Chat: tg.Chat{ID: from, Type: "private"}, Text: "⭐",
		Entities: []tg.MessageEntity{{Type: "custom_emoji", Length: 1, CustomEmojiID: id}}}}
}

// Kept asserts that exactly the emoji id was kept, by the admin actor.
func Kept(t testing.TB, store *emojilib.MemStore, id string, actor int64) {
	t.Helper()
	list, err := store.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].AddedBy != actor {
		t.Fatalf("want only %s from %d, kept %+v %v", id, actor, list, err)
	}
}
