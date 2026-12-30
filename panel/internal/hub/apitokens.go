package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/redisx"

	"github.com/mrjvadi/panel/internal/baseprog"
)

// Customer API tokens: how a customer's own code (not only the panel) calls
// the services. A token is "cb_" + 32 random bytes; only its SHA-256 is kept.
// The secret is shown once, when it is made, and is never logged or stored.

const (
	tokenPrefix       = "cb_"
	tokenLen          = len(tokenPrefix) + 43 // 32 bytes, base64url, no padding
	maxTokensPerUser  = 10
	maxTokenNameRunes = 40
	defaultPerMinute  = 60
	perUserPerDay     = 10000
	ipFailLimit       = 30 // failed authentications per client address per minute
)

// tokenStore is what the token store needs of Redis beyond authStore. The
// panel's redisx client has all of it; a narrower fake simply turns tokens off.
type tokenStore interface {
	authStore
	Del(ctx context.Context, keys ...string) error
	HSet(ctx context.Context, key string, fields map[string]string, ttl time.Duration) error
	HGetAll(ctx context.Context, key string) (map[string]string, error)
	HDel(ctx context.Context, key string, fields ...string) error
}

func (h *Hub) tokens() (tokenStore, bool) {
	if h.cfg.PanelAuth == nil {
		return nil, false
	}
	ts, ok := h.cfg.PanelAuth.(tokenStore)
	return ts, ok
}

type tokenRecord struct {
	ID      string    `json:"id"`
	Owner   int64     `json:"owner"`
	Name    string    `json:"name"`
	Prefix  string    `json:"prefix"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
}

type tokenView struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Prefix        string  `json:"prefix"`
	CreatedAt     string  `json:"created_at"`
	LastUsedAt    *string `json:"last_used_at"`
	RequestsToday int64   `json:"requests_today"`
	TotalRequests int64   `json:"total_requests"`
}

func hashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func keyTokenByHash(hash string) string { return "apitoken:h:" + hash }
func keyTokenIndex(owner int64) string  { return "apitoken:u:" + strconv.FormatInt(owner, 10) }
func keyTokenTotal(id string) string    { return "apitoken:t:" + id }
func keyTokenLast(id string) string     { return "apitoken:l:" + id }
func keyTokenDay(id, day string) string { return "apitoken:d:" + id + ":" + day }
func keyTokenMinute(id, service string, m int64) string {
	return "apitoken:m:" + id + ":" + service + ":" + strconv.FormatInt(m, 10)
}
func keyUserDay(owner int64, day string) string {
	return "apitoken:ud:" + strconv.FormatInt(owner, 10) + ":" + day
}

func (h *Hub) day() string { return h.now().UTC().Format("20060102") }

// ── session routes ─────────────────────────────────────────────────────────

func (h *Hub) needSession(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := h.user(r)
		if id == 0 {
			fail(w, http.StatusUnauthorized, "login required")
			return
		}
		if r.Method != http.MethodGet && !h.sameOrigin(r) {
			fail(w, http.StatusForbidden, "forbidden")
			return
		}
		fn(w, r, id)
	}
}

func (h *Hub) tokenGate(w http.ResponseWriter) (tokenStore, bool) {
	ts, ok := h.tokens()
	if !ok {
		fail(w, http.StatusServiceUnavailable, "ساخت توکن در این نصب فعال نیست")
		return nil, false
	}
	return ts, true
}

func (h *Hub) view(ctx context.Context, ts tokenStore, rec tokenRecord) tokenView {
	v := tokenView{ID: rec.ID, Name: rec.Name, Prefix: rec.Prefix, CreatedAt: rec.Created.UTC().Format(time.RFC3339)}
	v.TotalRequests = getInt(ctx, ts, keyTokenTotal(rec.ID))
	v.RequestsToday = getInt(ctx, ts, keyTokenDay(rec.ID, h.day()))
	if last := getInt(ctx, ts, keyTokenLast(rec.ID)); last > 0 {
		s := time.Unix(last, 0).UTC().Format(time.RFC3339)
		v.LastUsedAt = &s
	}
	return v
}

func getInt(ctx context.Context, ts tokenStore, key string) int64 {
	s, err := ts.Get(ctx, key)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func (h *Hub) ownerTokens(ctx context.Context, ts tokenStore, owner int64) ([]tokenRecord, error) {
	all, err := ts.HGetAll(ctx, keyTokenIndex(owner))
	if err != nil {
		return nil, err
	}
	out := make([]tokenRecord, 0, len(all))
	for _, v := range all {
		var rec tokenRecord
		if json.Unmarshal([]byte(v), &rec) == nil && rec.Owner == owner {
			out = append(out, rec)
		}
	}
	slices.SortFunc(out, func(a, b tokenRecord) int {
		if c := a.Created.Compare(b.Created); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (h *Hub) listTokens(w http.ResponseWriter, r *http.Request, owner int64) {
	ts, ok := h.tokenGate(w)
	if !ok {
		return
	}
	recs, err := h.ownerTokens(r.Context(), ts, owner)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "فهرست توکن‌ها در دسترس نیست")
		return
	}
	views := make([]tokenView, 0, len(recs))
	for _, rec := range recs {
		views = append(views, h.view(r.Context(), ts, rec))
	}
	reply(w, http.StatusOK, map[string]any{"tokens": views, "max": maxTokensPerUser})
}

func validTokenName(s string) bool {
	n := utf8.RuneCountInString(s)
	if n < 1 || n > maxTokenNameRunes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u202e' || r == '\u202d' || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

func (h *Hub) createToken(w http.ResponseWriter, r *http.Request, owner int64) {
	w.Header().Set("Cache-Control", "no-store")
	ts, ok := h.tokenGate(w)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "بدنهٔ درخواست معتبر نیست")
		return
	}
	name := strings.TrimSpace(in.Name)
	if !validTokenName(name) {
		fail(w, http.StatusBadRequest, "نام توکن باید بین ۱ تا ۴۰ نویسه و بدون نویسهٔ کنترلی باشد")
		return
	}
	ctx := r.Context()
	uid := strconv.FormatInt(owner, 10)
	// One creation at a time per person (also across replicas), and a slow
	// ceiling on how many may be made: the cap of ten live tokens is not a
	// licence to churn the store.
	if n, err := ts.Incr(ctx, "apitoken:creating:"+uid, 1, 5*time.Second); err != nil {
		fail(w, http.StatusServiceUnavailable, "ساخت توکن در دسترس نیست")
		return
	} else if n > 1 {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusTooManyRequests, "لطفاً چند ثانیه بعد دوباره تلاش کنید")
		return
	}
	if n, err := ts.Incr(ctx, "apitoken:cr:"+uid, 1, time.Hour); err != nil || n > 20 {
		w.Header().Set("Retry-After", "3600")
		fail(w, http.StatusTooManyRequests, "در یک ساعت بیش از حد توکن ساخته‌اید")
		return
	}
	existing, err := h.ownerTokens(ctx, ts, owner)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "ساخت توکن در دسترس نیست")
		return
	}
	if len(existing) >= maxTokensPerUser {
		reply(w, http.StatusConflict, map[string]string{"error": "به سقف ۱۰ توکن رسیده‌اید؛ یکی را باطل کنید", "reason": "token_limit"})
		return
	}
	var idb [8]byte
	var sec [32]byte
	if _, err := rand.Read(idb[:]); err != nil {
		fail(w, http.StatusInternalServerError, "ساخت توکن ممکن نشد")
		return
	}
	if _, err := rand.Read(sec[:]); err != nil {
		fail(w, http.StatusInternalServerError, "ساخت توکن ممکن نشد")
		return
	}
	secret := tokenPrefix + base64.RawURLEncoding.EncodeToString(sec[:])
	rec := tokenRecord{ID: hex.EncodeToString(idb[:]), Owner: owner, Name: name, Prefix: secret[:7],
		Hash: hashToken(secret), Created: h.now().UTC().Truncate(time.Second)}
	b, _ := json.Marshal(rec)
	if err := ts.Set(ctx, keyTokenByHash(rec.Hash), string(b), 0); err != nil {
		fail(w, http.StatusServiceUnavailable, "ساخت توکن در دسترس نیست")
		return
	}
	if err := ts.HSet(ctx, keyTokenIndex(owner), map[string]string{rec.ID: string(b)}, 0); err != nil {
		_ = ts.Del(ctx, keyTokenByHash(rec.Hash))
		fail(w, http.StatusServiceUnavailable, "ساخت توکن در دسترس نیست")
		return
	}
	v := h.view(ctx, ts, rec)
	reply(w, http.StatusCreated, struct {
		tokenView
		Token string `json:"token"`
	}{v, secret})
}

func (h *Hub) deleteToken(w http.ResponseWriter, r *http.Request, owner int64) {
	ts, ok := h.tokenGate(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	recs, err := h.ownerTokens(r.Context(), ts, owner)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "توکن‌ها در دسترس نیستند")
		return
	}
	i := slices.IndexFunc(recs, func(t tokenRecord) bool { return t.ID == id })
	if i < 0 {
		fail(w, http.StatusNotFound, "توکن پیدا نشد")
		return
	}
	rec := recs[i]
	ctx := r.Context()
	// Lookup key first: from this point the token no longer authenticates.
	if err := ts.Del(ctx, keyTokenByHash(rec.Hash), keyTokenTotal(rec.ID), keyTokenLast(rec.ID), keyTokenDay(rec.ID, h.day())); err != nil {
		fail(w, http.StatusServiceUnavailable, "باطل کردن توکن ممکن نشد")
		return
	}
	if err := ts.HDel(ctx, keyTokenIndex(owner), rec.ID); err != nil {
		fail(w, http.StatusServiceUnavailable, "باطل کردن توکن ممکن نشد")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── public API ─────────────────────────────────────────────────────────────

func corsHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("Access-Control-Allow-Origin", "*")
	hd.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	hd.Set("Access-Control-Allow-Headers", "X-API-Key, Authorization, Content-Type")
	hd.Set("Access-Control-Expose-Headers", "Retry-After, X-RateLimit-Limit, X-RateLimit-Remaining")
	hd.Set("Access-Control-Max-Age", "600")
}

func (h *Hub) apiFail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

const msgBadToken = "توکن نامعتبر است"

// tokenFrom reads the secret from X-API-Key or Authorization: Bearer. It is
// never logged. The shape check is free: most junk never reaches Redis.
func tokenFrom(r *http.Request) (string, bool) {
	t := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if t == "" {
		if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "Bearer ") {
			t = strings.TrimSpace(a[7:])
		}
	}
	if len(t) != tokenLen || !strings.HasPrefix(t, tokenPrefix) {
		return "", false
	}
	return t, true
}

func (h *Hub) perMinute(ctx context.Context, service string) int64 {
	h.offerMu.Lock()
	if c, ok := h.offerLimits[service]; ok && h.now().Before(c.until) {
		h.offerMu.Unlock()
		return c.n
	}
	h.offerMu.Unlock()
	n := int64(defaultPerMinute)
	if h.cfg.PanelAuth != nil {
		if o, err := baseprog.ReadOffer(ctx, h.cfg.PanelAuth, service); err == nil && o != nil && o.PerMinute > 0 {
			n = int64(o.PerMinute)
		}
	}
	h.offerMu.Lock()
	if h.offerLimits == nil {
		h.offerLimits = map[string]offerLimit{}
	}
	h.offerLimits[service] = offerLimit{n, h.now().Add(30 * time.Second)}
	h.offerMu.Unlock()
	return n
}

type offerLimit struct {
	n     int64
	until time.Time
}

func (h *Hub) publicAPI(w http.ResponseWriter, r *http.Request) {
	corsHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, OPTIONS")
		h.apiFail(w, http.StatusMethodNotAllowed, "فقط GET و POST پذیرفته می‌شود")
		return
	}
	ts, ok := h.tokens()
	if !ok || h.cfg.BaseProg == nil {
		h.apiFail(w, http.StatusServiceUnavailable, "API در این نصب فعال نیست")
		return
	}
	ctx := r.Context()
	addr := clientAddr(r)
	failKey := "apiv1:authfail:" + addr

	// Failures are counted only when a token is rejected, and over the limit
	// the answer changes from 401 to 429. A valid token is never refused for
	// the address it comes from: behind a CDN many visitors share one address.
	reject := func() {
		n, _ := ts.Incr(ctx, failKey, 1, time.Minute)
		if n > ipFailLimit {
			w.Header().Set("Retry-After", "60")
			h.apiFail(w, http.StatusTooManyRequests, "تلاش‌های ناموفق بیش از حد؛ کمی بعد دوباره تلاش کنید")
			return
		}
		h.apiFail(w, http.StatusUnauthorized, msgBadToken)
	}
	secret, ok := tokenFrom(r)
	if !ok {
		reject()
		return
	}
	hash := hashToken(secret)
	raw, err := ts.Get(ctx, keyTokenByHash(hash))
	if err != nil {
		if errors.Is(err, redisx.ErrNil) {
			reject()
			return
		}
		h.apiFail(w, http.StatusServiceUnavailable, "API فعلاً در دسترس نیست")
		return
	}
	var rec tokenRecord
	if json.Unmarshal([]byte(raw), &rec) != nil || rec.Hash != hash || rec.Owner == 0 {
		reject()
		return
	}

	service, endpoint := r.PathValue("service"), r.PathValue("endpoint")
	ep, found := baseprog.Find(service, endpoint)
	// A switched-off service answers exactly like an endpoint that is not there,
	// before anything is counted or asked of the upstream.
	if !found || !h.policy().Allows(ctx, service, h.isAdmin(rec.Owner)) {
		h.apiFail(w, http.StatusNotFound, "چنین endpointی وجود ندارد")
		return
	}

	// Limits are enforced before anything is asked of the upstream.
	limit := h.perMinute(ctx, service)
	minute := h.now().Unix() / 60
	n, err := ts.Incr(ctx, keyTokenMinute(rec.ID, service, minute), 1, 2*time.Minute)
	if err != nil {
		h.apiFail(w, http.StatusServiceUnavailable, "API فعلاً در دسترس نیست")
		return
	}
	w.Header().Set("X-RateLimit-Limit", strconv.FormatInt(limit, 10))
	remaining := limit - n
	if remaining < 0 {
		remaining = 0
	}
	w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(remaining, 10))
	if n > limit {
		w.Header().Set("Retry-After", strconv.FormatInt(60-h.now().Unix()%60, 10))
		h.apiFail(w, http.StatusTooManyRequests, "سقف درخواست در دقیقه پر شده است")
		return
	}
	day := h.day()
	if u, err := ts.Incr(ctx, keyUserDay(rec.Owner, day), 1, 36*time.Hour); err != nil {
		h.apiFail(w, http.StatusServiceUnavailable, "API فعلاً در دسترس نیست")
		return
	} else if u > perUserPerDay {
		w.Header().Set("Retry-After", strconv.FormatInt(int64(h.now().UTC().Truncate(24*time.Hour).Add(24*time.Hour).Sub(h.now().UTC()).Seconds()), 10))
		h.apiFail(w, http.StatusTooManyRequests, "سقف روزانهٔ حساب شما پر شده است")
		return
	}
	// Usage counters. Best effort: a failed counter must not fail the call.
	_, _ = ts.Incr(ctx, keyTokenTotal(rec.ID), 1, 0)
	_, _ = ts.Incr(ctx, keyTokenDay(rec.ID, day), 1, 36*time.Hour)
	_ = ts.Set(ctx, keyTokenLast(rec.ID), strconv.FormatInt(h.now().Unix(), 10), 0)

	var body []byte
	if r.Method == http.MethodPost {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, baseprog.MaxBodyBytes))
		if err != nil {
			h.apiFail(w, http.StatusRequestEntityTooLarge, "بدنهٔ درخواست بیش از ۱۶ کیلوبایت است")
			return
		}
	}
	payload, err := baseprog.BuildRequest(ep, r.URL.Query(), body)
	if err != nil {
		h.apiFail(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := h.cfg.BaseProg.Documented(ctx, service, endpoint, payload)
	if err != nil {
		var ce *baseprog.CallError
		if errors.As(err, &ce) {
			h.apiFail(w, ce.Status, ce.Message)
			return
		}
		h.apiFail(w, http.StatusBadGateway, "سرویس پشتیبان پاسخ درستی نداد")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (h *Hub) apiNotFound(w http.ResponseWriter, r *http.Request) {
	corsHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.apiFail(w, http.StatusNotFound, "چنین endpointی وجود ندارد")
}
