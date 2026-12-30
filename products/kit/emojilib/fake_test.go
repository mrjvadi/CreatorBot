package emojilib_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/tgfiles"
)

var webp = append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 16)...)

func packed(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

// fakeTG is a Telegram with a few emoji.
type fakeTG struct {
	stickers map[string]tgfiles.Sticker
	sets     map[string]tgfiles.StickerSet
	files    map[string][]byte
	lookups  int
}

func sticker(id, alt string, set string) tgfiles.Sticker {
	return tgfiles.Sticker{FileID: "f" + id, Type: "custom_emoji", Emoji: alt, SetName: set, CustomEmojiID: id}
}

func newTG() *fakeTG {
	return &fakeTG{stickers: map[string]tgfiles.Sticker{
		"11": sticker("11", "🔥", "Hot"), "12": sticker("12", "⭐", "Hot"),
	}, sets: map[string]tgfiles.StickerSet{
		"Hot":     {Name: "Hot", Title: "Hot set", StickerType: "custom_emoji", Stickers: []tgfiles.Sticker{sticker("11", "🔥", "Hot"), sticker("12", "⭐", "Hot")}},
		"Regular": {Name: "Regular", StickerType: "regular"},
	}, files: map[string][]byte{"f11": webp, "f12": webp}}
}

func (f *fakeTG) CustomEmojiStickers(_ context.Context, ids []string) ([]tgfiles.Sticker, error) {
	f.lookups++
	var out []tgfiles.Sticker
	for _, id := range ids {
		if s, ok := f.stickers[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeTG) StickerSet(_ context.Context, name string) (tgfiles.StickerSet, error) {
	if s, ok := f.sets[name]; ok {
		return s, nil
	}
	return tgfiles.StickerSet{}, &tg.APIError{Code: 400, Description: "Bad Request: STICKERSET_INVALID"}
}

func (f *fakeTG) Download(_ context.Context, id string, max int64) ([]byte, error) {
	data := f.files[id]
	if int64(len(data)) > max {
		return nil, tgfiles.ErrTooLarge
	}
	return data, nil
}

type fakeSearch struct {
	reply emojiv1.SearchReply
	err   error
	asked []string
}

func (s *fakeSearch) Search(_ context.Context, kind, q string) (emojiv1.SearchReply, error) {
	s.asked = append(s.asked, kind+":"+q)
	return s.reply, s.err
}

type rig struct {
	tg     *fakeTG
	store  *emojilib.MemStore
	search *fakeSearch
	lib    *emojilib.Library
	mux    *http.ServeMux
	on     bool
	admin  bool
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{tg: newTG(), store: &emojilib.MemStore{}, search: &fakeSearch{}, mux: http.NewServeMux(), on: true, admin: true}
	var err error
	r.lib, err = emojilib.New(emojilib.Options{Store: r.store, Telegram: r.tg, Search: r.search,
		On: func(context.Context) bool { return r.on }, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	err = r.lib.Routes(r.mux, emojilib.Access{Can: func(*http.Request) bool { return r.admin }, Actor: func(*http.Request) int64 { return 7 }})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) call(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func (r *rig) want(t *testing.T, method, path, body string, status int, has ...string) {
	t.Helper()
	w := r.call(method, path, body)
	if w.Code != status {
		t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	for _, s := range has {
		if !strings.Contains(w.Body.String(), s) {
			t.Fatalf("%s %s: %s lacks %q", method, path, w.Body, s)
		}
	}
}
