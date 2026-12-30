// Package creative validates and normalises a view ad's photo.
//
// The advertiser's bytes are untrusted: they are decoded (so a renamed
// executable or a decompression bomb is refused), flattened onto white,
// and re-encoded as JPEG. What is stored and served is the re-encoded copy,
// addressed by its sha256 — no metadata, no active content, one format.
package creative

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
)

// Limits. MaxInput bounds what an advertiser may send (the NATS message
// carries it base64-encoded, so adsv1.MaxCreativeBytes is the same number);
// MaxStored bounds the re-encoded copy; MaxSide stops a small file that
// decodes to a huge bitmap.
const (
	MaxInput  = 700 * 1024
	MaxStored = 1 << 20
	MaxSide   = 4096
	quality   = 85
)

// ErrInvalid reports a photo that is not acceptable.
var ErrInvalid = errors.New("creative: invalid photo")

// Image is a normalised photo.
type Image struct {
	SHA   string // hex sha256 of Bytes
	Bytes []byte // JPEG
}

// Normalise validates raw (JPEG or PNG only) and returns the stored copy.
func Normalise(raw []byte) (Image, error) {
	if len(raw) == 0 || len(raw) > MaxInput {
		return Image{}, fmt.Errorf("%w: size must be 1..%d bytes", ErrInvalid, MaxInput)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		return Image{}, fmt.Errorf("%w: only JPEG or PNG", ErrInvalid)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxSide || cfg.Height > MaxSide {
		return Image{}, fmt.Errorf("%w: sides must be 1..%d", ErrInvalid, MaxSide)
	}
	src, err := decode(raw, format)
	if err != nil {
		return Image{}, fmt.Errorf("%w: cannot decode", ErrInvalid)
	}
	b := src.Bounds()
	flat := image.NewRGBA(b)
	draw.Draw(flat, b, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, b, src, b.Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: quality}); err != nil {
		return Image{}, fmt.Errorf("%w: cannot encode", ErrInvalid)
	}
	if out.Len() > MaxStored {
		return Image{}, fmt.Errorf("%w: larger than %d bytes after encoding", ErrInvalid, MaxStored)
	}
	sum := sha256.Sum256(out.Bytes())
	return Image{SHA: hex.EncodeToString(sum[:]), Bytes: out.Bytes()}, nil
}

func decode(raw []byte, format string) (image.Image, error) {
	if format == "png" {
		return png.Decode(bytes.NewReader(raw))
	}
	return jpeg.Decode(bytes.NewReader(raw))
}
