package creative

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 255, A: 128})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAPngIsStoredAsAJpegAddressedByItsOwnHash(t *testing.T) {
	im, err := Normalise(pngBytes(t, 40, 30))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(im.Bytes)); err != nil || len(im.SHA) != 64 {
		t.Fatalf("not a jpeg or no hash: %v %q", err, im.SHA)
	}
	again, _ := Normalise(pngBytes(t, 40, 30))
	if again.SHA != im.SHA {
		t.Fatal("the same photo must have the same id")
	}
}

func TestOnlyJpegAndPngPhotosOfSaneSizeAreAccepted(t *testing.T) {
	var g bytes.Buffer
	_ = gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White}), nil)
	for name, raw := range map[string][]byte{
		"empty":    nil,
		"garbage":  []byte("MZ\x90\x00not an image"),
		"gif":      g.Bytes(),
		"too big":  append(pngBytes(t, 8, 8), make([]byte, MaxInput)...),
		"too wide": pngBytes(t, MaxSide+1, 1),
	} {
		_, err := Normalise(raw)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
