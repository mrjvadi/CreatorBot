package hub

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"strings"
)

// The public id.
//
// A bot's internal id ("inst:pur_…") is the platform's own key. Everything a
// CUSTOMER's browser sees — page URLs, /bots/<id>/ product panels, the paths
// and JSON of the customer API, links in Telegram — names a bot by its public
// uuid instead (creator: instances.public_id). This file is the whole
// translation, in one place, so no handler has to know about it:
//
//   - requests: on /api/ (not /api/admin/), a path segment or query value that
//     is a uuid of one of THIS person's bots becomes the internal id before
//     the mux sees it. A uuid that is not theirs is left alone, so the handler
//     answers exactly as it does for any unknown id.
//   - responses: any internal id in a customer JSON answer becomes its uuid;
//     one that is not the person's (or has no uuid) is blanked, never shown.
//   - the product proxy and /go resolve the same way (hub.go).
//
// A uuid is an address, never an authorization: the person's own bot list is
// the lookup table, and every handler still checks ownership as before. A
// creator without public ids (all PublicID empty) makes all of this a no-op.

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// isPublicID reports whether s is a canonical, lowercase uuid. Anything else
// (upper case, braces, trailing characters) is not an address.
func isPublicID(s string) bool { return uuidRe.MatchString(s) }

// internalRe finds what looks like an internal id inside JSON text: only
// characters that never need JSON escaping, so a byte-level replace is safe.
var internalRe = regexp.MustCompile(`inst[:_-][A-Za-z0-9_-]*`)

type idMaps struct {
	toPublic   map[string]string
	toInternal map[string]string
	// legacy: the person has bots but none has a public id (an old creator):
	// nothing is translated, so the app keeps working exactly as before.
	legacy bool
	failed bool // the lookup failed: ids are blanked, never passed through
}

func (h *Hub) idMaps(ctx context.Context, user int64) idMaps {
	m := idMaps{toPublic: map[string]string{}, toInternal: map[string]string{}}
	bots, err := h.dir.BotsFor(ctx, user)
	if err != nil {
		m.failed = true
		return m
	}
	for _, b := range bots {
		if b.PublicID != "" {
			m.toPublic[b.Instance] = b.PublicID
			m.toInternal[b.PublicID] = b.Instance
		}
	}
	m.legacy = len(bots) > 0 && len(m.toPublic) == 0
	return m
}

// publicOf is the uuid of one of the person's bots, or "".
func (h *Hub) publicOf(ctx context.Context, user int64, internal string) string {
	return h.idMaps(ctx, user).toPublic[internal]
}

func (m idMaps) rewrite(body []byte) []byte {
	if m.legacy {
		return body
	}
	return internalRe.ReplaceAllFunc(body, func(tok []byte) []byte {
		if pub, ok := m.toPublic[string(tok)]; ok {
			return []byte(pub)
		}
		if bytes.HasPrefix(tok, []byte("inst:")) {
			return nil
		}
		return tok
	})
}

// serveCustomerAPI wraps every customer /api/ request (not /api/admin/).
func (h *Hub) serveCustomerAPI(w http.ResponseWriter, r *http.Request) {
	user := h.user(r)
	if user == 0 { // the handler answers 401; nothing to translate
		h.mux.ServeHTTP(w, r)
		return
	}
	var maps *idMaps
	get := func() idMaps {
		if maps == nil {
			m := h.idMaps(r.Context(), user)
			maps = &m
		}
		return *maps
	}

	// Request: uuid -> internal, for this person's bots only.
	segs := strings.Split(r.URL.Path, "/")
	changed := false
	for i, s := range segs {
		if isPublicID(s) {
			if in, ok := get().toInternal[s]; ok {
				segs[i], changed = in, true
			}
		}
	}
	q := r.URL.Query()
	qchanged := false
	for k, vs := range q {
		for i, v := range vs {
			if isPublicID(v) {
				if in, ok := get().toInternal[v]; ok {
					vs[i], qchanged = in, true
				}
			}
		}
		q[k] = vs
	}
	if changed || qchanged {
		r2 := r.Clone(r.Context())
		if changed {
			r2.URL.Path = strings.Join(segs, "/")
			r2.URL.RawPath = ""
		}
		if qchanged {
			r2.URL.RawQuery = q.Encode()
		}
		r = r2
	}

	// Response: internal -> uuid.
	bw := &bufferedWriter{ResponseWriter: w, status: http.StatusOK}
	h.mux.ServeHTTP(bw, r)
	body := bw.buf.Bytes()
	if strings.Contains(w.Header().Get("Content-Type"), "json") && internalRe.Match(body) {
		body = get().rewrite(body)
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(bw.status)
	_, _ = w.Write(body)
}

type bufferedWriter struct {
	http.ResponseWriter
	buf    bytes.Buffer
	status int
}

func (b *bufferedWriter) WriteHeader(code int)        { b.status = code }
func (b *bufferedWriter) Write(p []byte) (int, error) { return b.buf.Write(p) }

// resolveBot turns what the browser named (a public uuid, or an old internal
// id) into the internal id, for this person's own bots. ok=false: a uuid that
// is not theirs. An old-form id is returned unchanged; the directory decides.
func (h *Hub) resolveBot(ctx context.Context, user int64, ref string) (internal string, ok bool) {
	if !isPublicID(ref) {
		return ref, true
	}
	in, ok := h.idMaps(ctx, user).toInternal[ref]
	return in, ok
}

// publicBotURL builds /bots/<public>/<rest>?<query> from a request
// to /bots/<old>/<rest>.
func publicBotURL(r *http.Request, public string) string {
	esc := r.URL.EscapedPath()
	rest := strings.TrimPrefix(esc, "/bots/")
	if i := strings.Index(rest, "/"); i >= 0 {
		rest = rest[i:]
	} else {
		rest = "/"
	}
	target := "/bots/" + public + rest
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	return target
}
