package emojilib_test

import (
	"net/http"
	"testing"

	"github.com/mrjvadi/products/kit/tgfiles"
)

var webm = []byte("\x1a\x45\xdf\xa3 moving")

// What a panel needs to draw the emoji a text already holds works with the
// library switched off: that switch is for searching and saving.
func TestEveryKindIsNamedAndServedEvenWithTheLibraryOff(t *testing.T) {
	r := newRig(t)
	r.on = false
	add := func(s tgfiles.Sticker, data []byte) {
		r.tg.stickers[s.CustomEmojiID], r.tg.files[s.FileID] = s, data
	}
	moving, film := sticker("31", "🎉", ""), sticker("32", "🎬", "")
	moving.IsAnimated, film.IsVideo = true, true
	add(moving, packed(`{"v":"5"}`))
	add(film, webm)

	r.want(t, "GET", "/api/emoji/kinds?ids=11,31,32,404404,abc,", "", http.StatusOK,
		`"id":"11","alt":"🔥","set":"Hot","kind":"static"`, `"id":"31","alt":"🎉","set":"","kind":"animated"`,
		`"id":"32","alt":"🎬","set":"","kind":"video"`)
	r.want(t, "GET", "/api/emoji/kinds?ids=404404", "", http.StatusOK, `"items":[]`)
	r.want(t, "GET", "/api/emoji/kinds", "", http.StatusOK, `"items":[]`)
	for path, kind := range map[string]string{
		"11": "image/webp", "11?thumb=1": "image/webp", "31": "application/json", "32": "video/webm",
	} {
		if w := r.call("GET", "/api/emoji/file/"+path, ""); w.Code != 200 || w.Header().Get("Content-Type") != kind {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	// No thumbnail: the panel draws the first frame from the file itself.
	r.want(t, "GET", "/api/emoji/file/31?thumb=1", "", http.StatusNotFound)
	r.want(t, "GET", "/api/emoji/file/32?thumb=1", "", http.StatusNotFound)
	r.want(t, "GET", "/api/emoji/search", "", http.StatusForbidden)

	r.admin = false
	r.want(t, "GET", "/api/emoji/kinds?ids=11", "", http.StatusForbidden)
}
