package transfer

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode"
)

func head(file string) ([]byte, error) {
	in, err := os.Open(file) //nolint:gosec // a file this package made
	if err != nil {
		return nil, ErrFailed
	}
	defer func() { _ = in.Close() }()
	buf := make([]byte, 1024)
	n, err := io.ReadFull(in, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, ErrFailed
	}
	return buf[:n], nil
}

func sniff(file string) (string, error) {
	b, err := head(file)
	if err != nil {
		return "", err
	}
	return http.DetectContentType(b), nil
}

func nameOf(res *http.Response) string {
	if _, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return CleanName(params["filename"])
	}
	return CleanName(path.Base(res.Request.URL.Path))
}

// CleanName keeps a name to one harmless line of at most 100 characters.
func CleanName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" .-_()‌", r) {
			return r
		}
		return '_'
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	if r := []rune(name); len(r) > 100 {
		ext := []rune(path.Ext(name))
		ext = ext[:min(len(ext), 12)]
		name = string(r[:100-len(ext)]) + string(ext)
	}
	if name == "" || name == "_" {
		return "file"
	}
	return name
}
