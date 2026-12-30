// Package spa serves a built single-page app from an fs.FS — typically one
// embedded with go:embed.
//
// Files are read once and held in memory with a content ETag, so a browser
// revalidates for free and a rebuilt binary is picked up at once. Nothing is
// cached by time: index.html is what names the assets, and an old index with
// new assets (or the reverse) is the failure mode this avoids.
//
// It is transport only: which paths are served, and to whom, is the caller's
// decision, made before the request reaches here (SDK-03).
package spa

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
)

// Handler serves the app.
type Handler struct {
	files map[string]file

	// Fallback, when set, is served for any GET whose path matches no file:
	// what a history-routed app needs so a deep link reloads. Off by
	// default; a hash-routed app never needs it, and a 404 for an unknown
	// asset is more useful than a page.
	Fallback string
}

type file struct {
	body []byte
	etag string
	mime string
}

// New reads every file under root. It fails when there is no index.html:
// that is a build that did not happen, and better found at start than at
// the first request.
func New(root fs.FS) (*Handler, error) {
	h := &Handler{files: map[string]file{}}
	err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		h.files["/"+p] = file{body: body, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, mime: mimeFor(p)}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("spa: read app: %w", err)
	}
	if _, ok := h.files["/index.html"]; !ok {
		return nil, fmt.Errorf("spa: no index.html (was the app built?)")
	}
	return h, nil
}

func mimeFor(p string) string {
	switch path.Ext(p) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// ServeHTTP serves one file. "/" is index.html.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := path.Clean("/" + r.URL.Path)
	if p == "/" {
		p = "/index.html"
	}
	f, ok := h.files[p]
	if !ok {
		if h.Fallback == "" {
			http.NotFound(w, r)
			return
		}
		f, ok = h.files[h.Fallback]
		if !ok {
			http.NotFound(w, r)
			return
		}
		p = h.Fallback
	}
	hdr := w.Header()
	hdr.Set("Content-Type", f.mime)
	hdr.Set("ETag", f.etag)
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if p == "/index.html" || path.Ext(p) == ".html" {
		// An app served here has no reason to be framed and every reason
		// not to be: whatever cookie the site holds is what a framing page
		// would be after.
		hdr.Set("X-Frame-Options", "DENY")
		hdr.Set("Referrer-Policy", "same-origin")
	}
	if r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(f.body)
}

// Has reports whether a path is a file of the app. The caller can use it to
// decide what is an asset request and what is an API or proxy path.
func (h *Handler) Has(p string) bool {
	p = path.Clean("/" + p)
	if p == "/" {
		p = "/index.html"
	}
	_, ok := h.files[p]
	return ok
}
