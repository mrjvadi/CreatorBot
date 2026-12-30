package transfer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

func downloader(t *testing.T, h http.HandlerFunc) (*Downloader, string) {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	d, err := NewDownloader(&netguard.Guard{Allow: func(a netip.AddrPort) bool { return a.Addr().IsLoopback() }}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.free = func(string) (int64, error) { return 100 << 30, nil }
	return d, srv.URL
}

func left(t *testing.T, d *Downloader) int {
	list, err := filepath.Glob(filepath.Join(d.dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func TestADownloadIsBoundedAndRefusesWhatIsNotAFile(t *testing.T) {
	d, base := downloader(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/private":
			w.WriteHeader(http.StatusForbidden)
		case "/page":
			_, _ = io.WriteString(w, "<!DOCTYPE html><html></html>")
		case "/endless": // no length is announced
			for range 100 {
				_, _ = io.WriteString(w, strings.Repeat("a", 1024))
				w.(http.Flusher).Flush()
			}
		default:
			w.Header().Set("Content-Disposition", `attachment; filename="../../etc/re port.txt"`)
			_, _ = io.WriteString(w, "hello")
		}
	})
	ctx := context.Background()
	for path, want := range map[string]error{"/private": ErrLogin, "/page": ErrPage, "/endless": ErrTooLarge} {
		if _, err := d.Fetch(ctx, base+path, 4096, nil); !errors.Is(err, want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if n := left(t, d); n != 0 {
		t.Errorf("%d files left behind", n)
	}
	f, err := d.Fetch(ctx, base+"/file", 4096, nil)
	if err != nil || f.Name != "re port.txt" || f.Size != 5 {
		t.Fatalf("%+v %v", f, err)
	}
	f.Remove()
	d.MaxTemp = 2
	if _, err := d.Fetch(ctx, base+"/file", 4096, nil); !errors.Is(err, ErrSpace) {
		t.Errorf("folder bound: %v", err)
	}
}

func TestTheInsideOfTheServerIsNotDownloaded(t *testing.T) {
	d, err := NewDownloader(&netguard.Guard{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"http://127.0.0.1/x", "http://169.254.169.254/", "file:///etc/passwd", "http://u:p@example.com/"} {
		if _, err := d.Fetch(context.Background(), address, 100, nil); err == nil {
			t.Errorf("%s was downloaded", address)
		}
	}
}

func TestABrokenDownloadIsResumedOnce(t *testing.T) {
	const whole = "0123456789"
	d, base := downloader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		if r.Header.Get("Range") == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(whole)))
			_, _ = io.WriteString(w, whole[:4])
			return // the connection closes short
		}
		w.Header().Set("Content-Range", "bytes 4-9/10")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, whole[4:])
	})
	f, err := d.Fetch(context.Background(), base+"/big", 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.Path); string(got) != whole {
		t.Errorf("got %q", got)
	}
}

func TestNothingThatRunsGetsAPublicLink(t *testing.T) {
	cases := map[string]struct {
		name, content string
		public        bool
	}{
		"picture": {"a.png", "\x89PNG\r\n\x1a\n", true}, "text": {"a.txt", "hello", true}, "archive": {"a.zip", "PK\x03\x04", true},
		"page by name": {"a.html", "x", false}, "page by content": {"a.jpg", "<html><body>pay here", false},
		"drawing": {"a.png", `<svg onload="x()">`, false}, "program": {"photo.jpg", "MZ\x90\x00", false},
		"script": {"notes.txt", "#!/bin/sh\nrm", false}, "app": {"game.apk", "PK\x03\x04", false},
	}
	for name, c := range cases {
		p := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(p, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		kind, err := sniff(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := Public(File{Path: p, Name: c.name, Type: kind}); got != c.public {
			t.Errorf("%s: %v", name, got)
		}
	}
}
