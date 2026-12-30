package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

// Banner pictures of view campaigns. Telegram fetches them by URL when a
// product calls sendPhoto, so the address is public: no session, no cookie.
// What keeps that safe is that the name is the picture's own SHA-256 (nobody
// can guess one, and the bytes must hash to it), the size is capped, and one
// address cannot hammer the ads service.

// CreativeSource fetches a stored picture by its SHA-256 (hex).
type CreativeSource interface {
	Creative(ctx context.Context, sha string) ([]byte, error)
}

// ErrNoCreative is what a source answers for a sha it does not hold.
var ErrNoCreative = errors.New("hub: no such creative")

const (
	maxCreativeBytes   = 1 << 20 // the ads service stores at most 1 MB
	mediaRatePerMinute = 120
	mediaFetchTimeout  = 5 * time.Second
)

func (h *Hub) mountAdsMedia() {
	h.mux.HandleFunc("GET /m/ads/{name}", h.adsCreative)
}

func (h *Hub) adsCreative(w http.ResponseWriter, r *http.Request) {
	sha, ok := creativeSHA(r.PathValue("name"))
	if !ok || h.cfg.Creatives == nil {
		http.NotFound(w, r)
		return
	}
	if !h.media.allow(clientAddr(r), h.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "try again later", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mediaFetchTimeout)
	defer cancel()
	b, err := h.cfg.Creatives.Creative(ctx, sha)
	switch {
	case errors.Is(err, ErrNoCreative):
		http.NotFound(w, r)
		return
	case err != nil:
		h.log.Warn("creative fetch failed", "err", err)
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	case len(b) == 0 || len(b) > maxCreativeBytes || !hashesTo(b, sha):
		h.log.Warn("creative rejected", "size", len(b))
		http.NotFound(w, r)
		return
	}
	ct := http.DetectContentType(b)
	if ct != "image/jpeg" && ct != "image/png" {
		http.NotFound(w, r)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", ct)
	hd.Set("Content-Length", strconv.Itoa(len(b)))
	hd.Set("Cache-Control", "public, max-age=31536000, immutable")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'")
	_, _ = w.Write(b)
}

// creativeSHA reads "<64 lowercase hex>.jpg" and nothing else.
func creativeSHA(name string) (string, bool) {
	sha, ok := strings.CutSuffix(name, ".jpg")
	if !ok || len(sha) != 64 {
		return "", false
	}
	for _, c := range sha {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return sha, true
}

func hashesTo(b []byte, sha string) bool {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]) == sha
}

// mediaLimiter is a per-address fixed window. Decorative traffic: it errs on
// the side of serving, and forgets idle addresses so it cannot grow.
type mediaLimiter struct {
	mu      sync.Mutex
	windows map[string]mediaWindow
}

type mediaWindow struct {
	start time.Time
	n     int
}

func (l *mediaLimiter) allow(addr string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows == nil {
		l.windows = map[string]mediaWindow{}
	}
	if len(l.windows) > 10000 {
		for k, w := range l.windows {
			if now.Sub(w.start) >= time.Minute {
				delete(l.windows, k)
			}
		}
	}
	w := l.windows[addr]
	if now.Sub(w.start) >= time.Minute {
		w = mediaWindow{start: now}
	}
	w.n++
	l.windows[addr] = w
	return w.n <= mediaRatePerMinute
}

// CreativesFrom serves pictures from the ads service through the console
// client. An unknown sha is ErrNoCreative; a failure is passed on.
func CreativesFrom(c interface {
	Creative(ctx context.Context, sha string) (adsv1.CreativeImage, error)
}) CreativeSource {
	return creativeAdapter{c}
}

type creativeAdapter struct {
	c interface {
		Creative(ctx context.Context, sha string) (adsv1.CreativeImage, error)
	}
}

func (a creativeAdapter) Creative(ctx context.Context, sha string) ([]byte, error) {
	img, err := a.c.Creative(ctx, sha)
	if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
		return nil, ErrNoCreative
	}
	return img.Bytes, err
}
