package miniapp

import (
	"bytes"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

// contentPolicy lets the page load only its own files and be framed only by
// Telegram's web clients.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; " +
	"frame-ancestors https://web.telegram.org https://*.telegram.org"

// SecurityHeaders sets what every answer of a Mini App carries.
func SecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// BotMeta is the tag of index.html the server fills with the bot's @username,
// for the screen shown outside Telegram.
const BotMeta = `<meta name="bot-username" content="">`

// served is the closed set of files: the two pages, the script of the second
// one and the hashed assets.
var served = regexp.MustCompile(`^(index\.html|open\.html|open\.js|assets/[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}\.` +
	`(js|css|woff2|woff|ttf|svg|png|jpg|webp|ico|json))$`)

var types = map[string]string{ //nolint:gochecknoglobals // a fixed table
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".webp": "image/webp", ".ico": "image/x-icon", ".json": "application/json",
}

// Static serves the built front-end below prefix (which ends in "/"): GET and
// HEAD of the closed set of files, anything else 404.
func Static(files fs.FS, prefix, botUsername string) (http.Handler, error) {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, errors.New("miniapp: the front-end has no index.html")
	}
	index = bytes.Replace(index, []byte(BotMeta),
		[]byte(`<meta name="bot-username" content="`+html.EscapeString(botUsername)+`">`), 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SecurityHeaders(w.Header())
		name, ok := strings.CutPrefix(r.URL.Path, prefix)
		if name == "" {
			name = "index.html"
		}
		if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) || !served.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		body := index
		if name != "index.html" {
			file, err := fs.ReadFile(files, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			body = file
		}
		w.Header().Set("Content-Type", types[path.Ext(name)])
		w.Header().Set("Cache-Control", cacheFor(name))
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	}), nil
}

// cacheFor keeps hashed files for good and asks again for the rest.
func cacheFor(name string) string {
	if strings.HasPrefix(name, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}
