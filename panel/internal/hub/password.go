package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"golang.org/x/crypto/argon2"
)

type authStore interface {
	Incr(context.Context, string, int64, time.Duration) (int64, error)
	GetDel(context.Context, string) (string, error)
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string, time.Duration) error
}

type authInput struct {
	TelegramID string `json:"telegram_id"`
	Token      string `json:"token"`
	Password   string `json:"password"`
	Bot        string `json:"bot,omitempty"` // /auth/enter: the public id on the page
}

const (
	saltSize       = 16
	digestSize     = 32
	passwordFormat = "argon2id-v1:"
	badCredentials = "invalid credentials"
)

func passwordDigest(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, digestSize)
}

func (h *Hub) authLimit(w http.ResponseWriter, r *http.Request, key string, max int64, window time.Duration) bool {
	count, err := h.cfg.PanelAuth.Incr(r.Context(), "limit:"+key, 1, window)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return false
	}
	if count > max {
		w.Header().Set("Retry-After", strconv.FormatInt(int64(window/time.Second), 10))
		fail(w, http.StatusTooManyRequests, "try again later")
		return false
	}
	return true
}

// clientAddr names the browser's address for rate limiting. Behind the reverse
// proxy every request comes from the proxy, which would put all visitors in
// one bucket; the proxy (a private address) appends the real one to
// X-Forwarded-For, so only the last entry counts and only from such a peer:
// anything before it came from the browser and can be made up.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	if addr = addr.Unmap(); addr.IsPrivate() || addr.IsLoopback() {
		if all := r.Header.Values("X-Forwarded-For"); len(all) > 0 {
			list := strings.Split(all[len(all)-1], ",")
			if fwd, err := netip.ParseAddr(strings.TrimSpace(list[len(list)-1])); err == nil {
				addr = fwd.Unmap()
			}
		}
	}
	if addr.Is6() {
		// One subscriber holds a whole /64.
		if net64, err := addr.Prefix(64); err == nil {
			return net64.String()
		}
	}
	return addr.String()
}

// authMethod is the monitoring method of a POST sign-in endpoint.
func authMethod(endpoint string) string {
	switch endpoint {
	case "link":
		return monitorv1.LoginCreatorLink
	case "enroll":
		return monitorv1.LoginPasswordEnroll
	case "enter":
		return monitorv1.LoginEntry
	default:
		return monitorv1.LoginPassword
	}
}

func (h *Hub) readAuth(w http.ResponseWriter, r *http.Request, endpoint string, in *authInput) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if h.cfg.PanelAuth == nil {
		fail(w, http.StatusNotFound, "no such endpoint")
		return false
	}
	if !h.sameOrigin(r) {
		h.loginFailed(authMethod(endpoint), monitorv1.LoginReasonBadRequest, 0, "")
		fail(w, http.StatusForbidden, "forbidden")
		return false
	}
	if !h.authLimit(w, r, endpoint+":peer:"+clientAddr(r), 60, time.Minute) ||
		!h.authLimit(w, r, endpoint+":global", 240, time.Minute) {
		h.loginFailed(authMethod(endpoint), monitorv1.LoginReasonRateLimited, 0, "")
		return false
	}

	body := http.MaxBytesReader(w, r.Body, 8192)
	defer body.Close()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(in); err != nil || decoder.Decode(new(any)) != io.EOF {
		h.loginFailed(authMethod(endpoint), monitorv1.LoginReasonBadRequest, 0, "")
		fail(w, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

// redeemCreatorLink spends a one-time link. The reason is for monitoring
// (LAW-MONITOR-02); the answer to the browser stays one uniform refusal.
func (h *Hub) redeemCreatorLink(w http.ResponseWriter, r *http.Request, purpose, token string) (int64, string, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(token) != 43 || len(raw) != 32 {
		fail(w, http.StatusUnauthorized, "invalid or expired link")
		return 0, monitorv1.LoginReasonInvalidLink, false
	}
	digest := sha256.Sum256(raw)
	value, err := h.cfg.PanelAuth.GetDel(r.Context(), "link:"+purpose+":"+hex.EncodeToString(digest[:]))
	if err != nil && !errors.Is(err, redisx.ErrNil) {
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return 0, monitorv1.LoginReasonUnavailable, false
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusUnauthorized, "invalid or expired link")
		return 0, monitorv1.LoginReasonInvalidLink, false
	}
	return id, "", true
}

func (h *Hub) creatorLogin(w http.ResponseWriter, r *http.Request) {
	var in authInput
	if !h.readAuth(w, r, "link", &in) {
		return
	}
	if id, reason, ok := h.redeemCreatorLink(w, r, "login", in.Token); ok {
		h.sessions.Issue(w, id, h.now())
		h.loginOK(monitorv1.LoginCreatorLink, id, "", "", "")
		w.WriteHeader(http.StatusNoContent)
	} else {
		h.loginFailed(monitorv1.LoginCreatorLink, reason, 0, "")
	}
}

func (h *Hub) passwordSlot(w http.ResponseWriter) bool {
	select {
	case h.passwordWork <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "try again later")
		return false
	}
}

func (h *Hub) passwordEnroll(w http.ResponseWriter, r *http.Request) {
	var in authInput
	if !h.readAuth(w, r, "enroll", &in) {
		return
	}
	if len(in.Password) > 1024 || utf8.RuneCountInString(in.Password) < 15 {
		h.loginFailed(monitorv1.LoginPasswordEnroll, monitorv1.LoginReasonBadRequest, 0, "")
		fail(w, http.StatusBadRequest, "invalid password length")
		return
	}
	if !h.passwordSlot(w) {
		h.loginFailed(monitorv1.LoginPasswordEnroll, monitorv1.LoginReasonRateLimited, 0, "")
		return
	}
	defer func() { <-h.passwordWork }()
	id, reason, ok := h.redeemCreatorLink(w, r, "enroll", in.Token)
	if !ok {
		h.loginFailed(monitorv1.LoginPasswordEnroll, reason, 0, "")
		return
	}

	var salt [saltSize]byte
	if _, err := rand.Read(salt[:]); err != nil {
		h.loginFailed(monitorv1.LoginPasswordEnroll, monitorv1.LoginReasonUnavailable, id, "")
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	record := append(salt[:], passwordDigest(in.Password, salt[:])...)
	value := passwordFormat + base64.RawStdEncoding.EncodeToString(record)
	key := "password:" + strconv.FormatInt(id, 10)
	if err := h.cfg.PanelAuth.Set(r.Context(), key, value, 0); err != nil {
		h.loginFailed(monitorv1.LoginPasswordEnroll, monitorv1.LoginReasonUnavailable, id, "")
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	h.loginOK(monitorv1.LoginPasswordEnroll, id, "", "", "")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) passwordLogin(w http.ResponseWriter, r *http.Request) {
	var in authInput
	if !h.readAuth(w, r, "password", &in) {
		return
	}
	id, err := strconv.ParseInt(in.TelegramID, 10, 64)
	if err != nil || id <= 0 || len(in.Password) > 1024 {
		h.loginFailed(monitorv1.LoginPassword, monitorv1.LoginReasonBadPassword, 0, "")
		fail(w, http.StatusUnauthorized, badCredentials)
		return
	}
	uid := strconv.FormatInt(id, 10)
	// The tight limit is per account AND address: counted per account alone, a
	// stranger who knows someone's Telegram id could keep them locked out. The
	// loose one still bounds guessing from many addresses.
	if !h.authLimit(w, r, "account:"+uid+":"+clientAddr(r), 10, 5*time.Minute) ||
		!h.authLimit(w, r, "account:"+uid, 100, 5*time.Minute) || !h.passwordSlot(w) {
		h.loginFailed(monitorv1.LoginPassword, monitorv1.LoginReasonRateLimited, id, "")
		return
	}
	defer func() { <-h.passwordWork }()
	value, err := h.cfg.PanelAuth.Get(r.Context(), "password:"+uid)
	if err != nil && !errors.Is(err, redisx.ErrNil) {
		h.loginFailed(monitorv1.LoginPassword, monitorv1.LoginReasonUnavailable, id, "")
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	var record [saltSize + digestSize]byte
	found := false
	if len(value) > len(passwordFormat) && value[:len(passwordFormat)] == passwordFormat {
		decoded, decodeErr := base64.RawStdEncoding.DecodeString(value[len(passwordFormat):])
		if decodeErr == nil && len(decoded) == len(record) {
			copy(record[:], decoded)
			found = true
		}
	}
	matches := subtle.ConstantTimeCompare(passwordDigest(in.Password, record[:saltSize]), record[saltSize:])
	if matches != 1 || !found {
		h.loginFailed(monitorv1.LoginPassword, monitorv1.LoginReasonBadPassword, id, "")
		fail(w, http.StatusUnauthorized, badCredentials)
		return
	}
	h.sessions.Issue(w, id, h.now())
	h.loginOK(monitorv1.LoginPassword, id, "", "", "")
	w.WriteHeader(http.StatusNoContent)
}
