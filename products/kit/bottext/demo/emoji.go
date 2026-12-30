package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"

	"github.com/mrjvadi/products/kit/emojilib"
	"github.com/mrjvadi/products/kit/tgfiles"
)

// fakeEmoji stands in for Telegram and the platform's search: drawn pictures,
// every seventh one animated. With EMOJI_PICTURES set to a folder of .webm and
// .webp files, two of every three show those files instead.
type fakeEmoji struct{}

// realPicture is the folder's file for emoji n, if the folder is used for it.
func realPicture(n int) (string, bool) {
	dir := os.Getenv("EMOJI_PICTURES")
	ext := map[int]string{0: "*.webp", 1: "*.webm"}[n%3]
	if dir == "" || ext == "" {
		return "", false
	}
	files, err := filepath.Glob(filepath.Join(dir, ext))
	if err != nil || len(files) == 0 {
		return "", false
	}
	return files[n%len(files)], true
}

func sticker(n int) tgfiles.Sticker {
	alts := []string{"⭐", "🔥", "✅", "🎁", "💎", "🚀", "❤️"}
	s := tgfiles.Sticker{FileID: "f" + strconv.Itoa(n), Type: "custom_emoji", CustomEmojiID: strconv.Itoa(n),
		Emoji: alts[n%len(alts)], SetName: "DemoPack", IsAnimated: n%7 == 0 || os.Getenv("EMOJI_PICTURES") != ""}
	if file, ok := realPicture(n); ok {
		// Without a thumbnail, as some sets are.
		s.IsAnimated, s.IsVideo = false, strings.HasSuffix(file, ".webm")
		return s
	}
	s.Thumbnail = &struct {
		FileID string `json:"file_id"`
	}{FileID: "t" + strconv.Itoa(n)}
	return s
}

func (fakeEmoji) CustomEmojiStickers(_ context.Context, ids []string) ([]tgfiles.Sticker, error) {
	var out []tgfiles.Sticker
	for _, id := range ids {
		if n, err := strconv.Atoi(id); err == nil {
			out = append(out, sticker(n))
		}
	}
	return out, nil
}

func (fakeEmoji) StickerSet(_ context.Context, name string) (tgfiles.StickerSet, error) {
	set := tgfiles.StickerSet{Name: name, Title: "Demo pack", StickerType: "custom_emoji"}
	for n := 100; n < 160; n++ {
		set.Stickers = append(set.Stickers, sticker(n))
	}
	return set, nil
}

func (fakeEmoji) Download(_ context.Context, id string, _ int64) ([]byte, error) {
	n, err := strconv.Atoi(id[1:])
	if err != nil {
		return nil, err
	}
	if file, ok := realPicture(n); ok {
		return os.ReadFile(filepath.Clean(file))
	}
	if _, real := os.LookupEnv("EMOJI_PICTURES"); strings.HasPrefix(id, "f") && (n%7 == 0 || real) {
		return spinning(n), nil
	}
	return dot(n), nil
}

func hue(n int) color.RGBA {
	shade := func(step int) uint8 { return uint8(60 + n*step%180) } //nolint:gosec // below 240
	return color.RGBA{R: shade(73), G: shade(131), B: shade(47), A: 255}
}

func dot(n int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for x := range 100 {
		for y := range 100 {
			if d := (x-50)*(x-50) + (y-50)*(y-50); d < 46*46 && (d > (n%4)*120) {
				img.Set(x, y, hue(n))
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// spinning is a small TGS: a square turning.
func spinning(n int) []byte {
	c := hue(n)
	doc := fmt.Sprintf(`{"v":"5.5.7","fr":30,"ip":0,"op":60,"w":512,"h":512,"layers":[{"ty":4,"ip":0,"op":60,"st":0,`+
		`"ks":{"o":{"a":0,"k":100},"p":{"a":0,"k":[256,256]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},`+
		`"r":{"a":1,"k":[{"t":0,"s":[0],"e":[360],"i":{"x":[1],"y":[1]},"o":{"x":[0],"y":[0]}},{"t":60}]}},`+
		`"shapes":[{"ty":"gr","it":[{"ty":"rc","p":{"a":0,"k":[0,0]},"s":{"a":0,"k":[300,300]},"r":{"a":0,"k":60}},`+
		`{"ty":"fl","c":{"a":0,"k":[%.2f,%.2f,%.2f,1]},"o":{"a":0,"k":100}},`+
		`{"ty":"tr","p":{"a":0,"k":[0,0]},"a":{"a":0,"k":[0,0]},"s":{"a":0,"k":[100,100]},"r":{"a":0,"k":0},"o":{"a":0,"k":100}}]}]}]}`,
		float64(c.R)/255, float64(c.G)/255, float64(c.B)/255)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(doc))
	_ = z.Close()
	return b.Bytes()
}

// Search answers like the platform: featured and found sets, or emoji alike.
func (fakeEmoji) Search(_ context.Context, kind, _ string) (emojiv1.SearchReply, error) {
	out := emojiv1.SearchReply{}
	if kind == emojiv1.KindEmoji {
		for n := 200; n < 240; n++ {
			out.IDs = append(out.IDs, strconv.Itoa(n))
		}
		return out, nil
	}
	for i, title := range []string{"Animated Stars", "Shop icons", "News and alerts"} {
		out.Sets = append(out.Sets, emojiv1.Set{Name: "Demo" + strconv.Itoa(i), Title: title, Count: 40 + i, Cover: strconv.Itoa(300 + i)})
	}
	return out, nil
}

// emojiRoutes mounts the picker's API with 240 saved emoji.
func emojiRoutes(mux *http.ServeMux) error {
	lib, err := emojilib.New(emojilib.Options{Store: &emojilib.MemStore{}, Telegram: fakeEmoji{}, Search: fakeEmoji{}})
	if err != nil {
		return err
	}
	for n := 1; n <= 240; n++ {
		if err := lib.Keep(context.Background(), 1, strconv.Itoa(n)); err != nil {
			return err
		}
	}
	return lib.Routes(mux, emojilib.Access{
		Can:   func(*http.Request) bool { return true },
		Actor: func(*http.Request) int64 { return 1 },
		Places: func(*http.Request) emojilib.Places {
			return emojilib.Places{Groups: emojilib.Unknown, Channels: emojilib.No}
		},
	})
}
