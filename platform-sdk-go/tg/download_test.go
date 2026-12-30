package tg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDownloadFileFetchesThroughGetFileAndRefusesTooLargeOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/a.jpg","file_size":5}}`))
		case strings.HasSuffix(r.URL.Path, "/photos/a.jpg"):
			_, _ = w.Write([]byte("hello"))
		}
	}))
	defer srv.Close()
	c, err := New("1:abc", WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.DownloadFile(context.Background(), "f", 10)
	if err != nil || string(b) != "hello" {
		t.Fatalf("got %q %v", b, err)
	}
	if _, err := c.DownloadFile(context.Background(), "f", 4); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("limit not enforced: %v", err)
	}
}
