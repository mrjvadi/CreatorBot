package emojilib

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/mrjvadi/products/kit/tgfiles"
)

// Telegram's limits are 64 KB for a TGS and 256 KB for a video emoji; older
// sets are a little over, so the bounds are twice that.
const (
	maxPicture = 256 << 10
	maxVideo   = 512 << 10
	maxPacked  = 128 << 10
	maxLottie  = 1 << 20
)

// File is what a browser draws.
type File struct {
	Data []byte
	// Type is one of image/webp, image/png, image/jpeg, video/webm or
	// application/json (an unpacked TGS).
	Type string
}

// File fetches the picture of a custom emoji with the bot's own token; thumb
// asks for its still picture. The kind is read from the bytes, never from what
// Telegram says, and anything else is ErrKind.
func (l *Library) File(ctx context.Context, id string, thumb bool) (File, error) {
	if !ValidID(id) {
		return File{}, ErrNotFound
	}
	key := id
	if thumb {
		key += ":thumb"
	}
	if f, ok := l.files.get(key); ok {
		return f, nil
	}
	if _, err := l.Describe(ctx, []string{id}); err != nil {
		return File{}, err
	}
	s, ok := l.stickers.get(id)
	if !ok {
		return File{}, ErrNotFound
	}
	f, err := l.fetch(ctx, s, thumb)
	if err != nil {
		return File{}, err
	}
	l.files.put(key, f)
	return f, nil
}

func (l *Library) fetch(ctx context.Context, s tgfiles.Sticker, thumb bool) (File, error) {
	fileID, max := s.FileID, int64(maxPicture)
	switch {
	case thumb && s.Thumbnail != nil:
		fileID = s.Thumbnail.FileID
	case thumb && (s.IsAnimated || s.IsVideo):
		return File{}, ErrNotFound // no still picture: the player draws it
	case s.IsVideo:
		max = maxVideo
	case s.IsAnimated:
		max = maxPacked
	}
	data, err := l.Telegram.Download(ctx, fileID, max)
	if errors.Is(err, tgfiles.ErrTooLarge) {
		return File{}, ErrTooLarge
	}
	if err != nil {
		return File{}, err
	}
	return sniff(data)
}

func sniff(data []byte) (File, error) {
	switch {
	case len(data) > 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return File{Data: data, Type: "image/webp"}, nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return File{Data: data, Type: "image/png"}, nil
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return File{Data: data, Type: "image/jpeg"}, nil
	case bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")):
		return File{Data: data, Type: "video/webm"}, nil
	case bytes.HasPrefix(data, []byte("\x1f\x8b")):
		return unpack(data)
	}
	return File{}, ErrKind
}

// unpack reads a TGS, never more than maxLottie of it.
func unpack(data []byte) (File, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return File{}, ErrKind
	}
	out, err := io.ReadAll(io.LimitReader(r, maxLottie+1))
	switch {
	case err != nil:
		return File{}, ErrKind
	case len(out) > maxLottie:
		return File{}, ErrTooLarge
	case !json.Valid(out):
		return File{}, ErrKind
	}
	return File{Data: out, Type: "application/json"}, nil
}
