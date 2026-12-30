package spa

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func app() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte(`<!doctype html><div id="root"></div>`)},
		"assets/app.js":    {Data: []byte(`console.log(1)`)},
		"assets/index.css": {Data: []byte(`body{}`)},
	}
}

func get(h http.Handler, method, p string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, p, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRequiresIndex(t *testing.T) {
	if _, err := New(fstest.MapFS{"assets/app.js": {Data: []byte("x")}}); err == nil {
		t.Fatal("an app without index.html should be refused at start")
	}
}

func TestServesFilesWithTypesAndETags(t *testing.T) {
	h, err := New(app())
	if err != nil {
		t.Fatal(err)
	}
	w := get(h, "GET", "/", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "root") {
		t.Fatalf("index: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("index should refuse framing")
	}
	w = get(h, "GET", "/assets/app.js", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("js: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w.Header().Get("X-Frame-Options") != "" {
		t.Fatal("assets need no frame header")
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("etag %q cache %q", etag, w.Header().Get("Cache-Control"))
	}
	if w = get(h, "GET", "/assets/app.js", map[string]string{"If-None-Match": etag}); w.Code != http.StatusNotModified {
		t.Fatalf("revalidation: %d", w.Code)
	}
	if w = get(h, "GET", "/assets/index.css", map[string]string{"If-None-Match": etag}); w.Code != 200 {
		t.Fatalf("another file's etag must not match: %d", w.Code)
	}
	if w = get(h, "HEAD", "/assets/app.js", nil); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("head: %d %d bytes", w.Code, w.Body.Len())
	}
}

func TestUnknownPathsAnd404(t *testing.T) {
	h, _ := New(app())
	if w := get(h, "GET", "/nope.js", nil); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	if w := get(h, "GET", "/../index.html", nil); w.Code != 200 {
		t.Fatalf("cleaned path should still resolve: %d", w.Code)
	}
	if w := get(h, "POST", "/", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post: %d", w.Code)
	}
	if !h.Has("/assets/app.js") || h.Has("/api/x") || !h.Has("/") {
		t.Fatal("Has")
	}
}

func TestFallback(t *testing.T) {
	h, _ := New(app())
	h.Fallback = "/index.html"
	w := get(h, "GET", "/bots/anything", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "root") {
		t.Fatalf("fallback: %d %s", w.Code, w.Body.String())
	}
	h.Fallback = "/missing.html"
	if w = get(h, "GET", "/x", nil); w.Code != 404 {
		t.Fatalf("bad fallback: %d", w.Code)
	}
}
