package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakeCreatives struct {
	by    map[string][]byte
	err   error
	calls int
}

func (f *fakeCreatives) Creative(_ context.Context, sha string) ([]byte, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if b, ok := f.by[sha]; ok {
		return b, nil
	}
	return nil, ErrNoCreative
}

var tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (hs *harness) media(name string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/m/ads/"+name, nil)
	r.RemoteAddr = "203.0.113.9:4000"
	w := httptest.NewRecorder()
	hs.h.ServeHTTP(w, r)
	return w
}

func TestAPictureIsServedPubliclyAndImmutably(t *testing.T) {
	hs := newHarness(t)
	sha := shaOf(tinyPNG)
	hs.h.cfg.Creatives = &fakeCreatives{by: map[string][]byte{sha: tinyPNG}}
	w := hs.media(sha + ".jpg")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("cache-control %q", cc)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("a public picture sets no cookie")
	}
}

func TestAMalformedNameNeverReachesTheAdsService(t *testing.T) {
	hs := newHarness(t)
	src := &fakeCreatives{by: map[string][]byte{}}
	hs.h.cfg.Creatives = src
	for _, n := range []string{"abc.jpg", shaOf(tinyPNG), shaOf(tinyPNG) + ".png", "..%2f..%2fetc.jpg", "ABCDEF" + shaOf(tinyPNG)[6:] + ".jpg"} {
		if w := hs.media(n); w.Code != http.StatusNotFound {
			t.Errorf("%q: %d", n, w.Code)
		}
	}
	if src.calls != 0 {
		t.Fatalf("source asked %d times", src.calls)
	}
}

func TestBytesThatDoNotHashToTheNameAreNotServed(t *testing.T) {
	hs := newHarness(t)
	sha := shaOf([]byte("something else"))
	hs.h.cfg.Creatives = &fakeCreatives{by: map[string][]byte{sha: tinyPNG}}
	if w := hs.media(sha + ".jpg"); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestOnlyImagesAreServed(t *testing.T) {
	hs := newHarness(t)
	html := []byte("<html><script>alert(1)</script></html>")
	hs.h.cfg.Creatives = &fakeCreatives{by: map[string][]byte{shaOf(html): html}}
	if w := hs.media(shaOf(html) + ".jpg"); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestAnOversizedPictureIsNotServed(t *testing.T) {
	hs := newHarness(t)
	big := append(append([]byte{}, tinyPNG...), make([]byte, maxCreativeBytes)...)
	hs.h.cfg.Creatives = &fakeCreatives{by: map[string][]byte{shaOf(big): big}}
	if w := hs.media(shaOf(big) + ".jpg"); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestOneAddressIsRateLimited(t *testing.T) {
	hs := newHarness(t)
	sha := shaOf(tinyPNG)
	hs.h.cfg.Creatives = &fakeCreatives{by: map[string][]byte{sha: tinyPNG}}
	var last int
	for i := 0; i <= mediaRatePerMinute; i++ {
		last = hs.media(sha + ".jpg").Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("last = %d", last)
	}
	hs.now = hs.now.Add(time.Minute)
	if w := hs.media(sha + ".jpg"); w.Code != http.StatusOK {
		t.Fatalf("after the window: %d", w.Code)
	}
}
