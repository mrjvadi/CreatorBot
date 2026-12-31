// Package session is the hub's login cookie: who this browser is, signed.
//
// The cookie holds the Telegram id, an expiry, the authentication time
// (fresh-auth checks, LAW-WEBSEC-01) and a session version, HMAC-signed with
// a secret only the hub has. The version is checked against the shared
// panel-auth store by the hub when that store is wired, so logout, a
// password change or an access removal revokes every copied cookie; without
// the store the short TTL is the floor. The name carries the __Host- prefix
// whenever the cookie is Secure, so a sibling subdomain cannot plant a
// same-name cookie (cookie tossing / fixation).
package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Name is the cookie name. The __Host- prefix requires Secure, Path=/ and
// no Domain, all of which Issue sets; on a plain-http development origin the
// browser would refuse the prefixed name, so Issue falls back to LegacyName
// there and Read accepts both names (never the old 3-part value format).
const Name = "__Host-panel_session"

// LegacyName is the pre-__Host- cookie name, still read (and cleared) so an
// upgrade does not strand a browser, and used on insecure dev origins.
const LegacyName = "panel_session"

// TTL is how long a login lasts. Short on purpose: it is the revocation
// floor when no shared session-version store is wired.
const TTL = 2 * time.Hour

// FreshWindow is how long after authentication a money/access/token action
// may run without logging in again (LAW-WEBSEC-01).
const FreshWindow = 10 * time.Minute

// Manager signs and reads cookies.
type Manager struct {
	secret []byte
	secure bool
}

// New builds a manager. secure marks cookies HTTPS-only; it is off only for
// local development.
func New(secret []byte, secure bool) (*Manager, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("session: the secret must be at least 32 bytes")
	}
	return &Manager{secret: secret, secure: secure}, nil
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// name is the cookie name this manager issues: __Host- only over HTTPS.
func (m *Manager) name() string {
	if m.secure {
		return Name
	}
	return LegacyName
}

// Issue sets a cookie for the user at session version 0.
func (m *Manager) Issue(w http.ResponseWriter, telegramID int64, now time.Time) {
	m.IssueVersion(w, telegramID, 0, now)
}

// IssueVersion sets a cookie carrying the user's current session version.
// The hub reads the version from the shared store at login; RevokeAll bumps
// it there and every older cookie stops working on its next request.
func (m *Manager) IssueVersion(w http.ResponseWriter, telegramID int64, version int64, now time.Time) {
	exp := now.Add(TTL)
	payload := strconv.FormatInt(telegramID, 10) + "." + strconv.FormatInt(exp.Unix(), 10) + "." +
		strconv.FormatInt(now.Unix(), 10) + "." + strconv.FormatInt(version, 10) + "." + rand.Text()
	http.SetCookie(w, &http.Cookie{
		Name:     m.name(),
		Value:    payload + "." + m.sign(payload),
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(TTL / time.Second),
		HttpOnly: true,
		Secure:   m.secure,
		// Lax, not Strict: Strict would drop the cookie on the jump from
		// Telegram's login redirect, and Lax still blocks the cross-site POST
		// that CSRF needs.
		SameSite: http.SameSiteLaxMode,
	})
	if m.secure {
		// Drop any pre-__Host- cookie so the browser holds one truth.
		http.SetCookie(w, &http.Cookie{Name: LegacyName, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	}
}

// Clear logs out: both cookie names, with the same flags Issue used.
func (m *Manager) Clear(w http.ResponseWriter) {
	for _, name := range []string{Name, LegacyName} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
	}
}

// ClearBot removes the bot-scoped entry cookie for one bot, and the
// path=/ variant a browser may hold, so logout leaves no way back in.
func (m *Manager) ClearBot(w http.ResponseWriter, bot string) {
	paths := []string{"/"}
	if bot != "" {
		paths = append(paths, BotCookiePath(bot))
	}
	for _, path := range paths {
		http.SetCookie(w, &http.Cookie{Name: BotName, Value: "", Path: path, MaxAge: -1,
			HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
	}
}

// Claims is a verified login cookie.
type Claims struct {
	TelegramID int64
	AuthTime   time.Time // when the person authenticated (fresh-auth)
	Version    int64     // session version at issue (revocation)
}

// Read returns the logged-in user, or 0.
func (m *Manager) Read(r *http.Request, now time.Time) int64 {
	c, ok := m.ReadClaims(r, now)
	if !ok {
		return 0
	}
	return c.TelegramID
}

// ReadClaims verifies the cookie. Only the current 6-part format
// (id.exp.auth_time.version.nonce.mac) is accepted; the old 3/4-part
// cookies are refused, so an upgrade forces one fresh login instead of
// honouring a cookie with no auth_time and no version. A non-positive id
// is refused even with a valid MAC.
func (m *Manager) ReadClaims(r *http.Request, now time.Time) (Claims, bool) {
	var c *http.Cookie
	for _, name := range []string{Name, LegacyName} {
		if got, err := r.Cookie(name); err == nil && got.Value != "" {
			c = got
			break
		}
	}
	if c == nil {
		return Claims{}, false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 6 {
		return Claims{}, false
	}
	payload, proof := strings.Join(parts[:5], "."), parts[5]
	if subtle.ConstantTimeCompare([]byte(m.sign(payload)), []byte(proof)) != 1 {
		return Claims{}, false
	}
	id, err1 := strconv.ParseInt(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	authAt, err3 := strconv.ParseInt(parts[2], 10, 64)
	version, err4 := strconv.ParseInt(parts[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil ||
		id <= 0 || version < 0 || authAt <= 0 || !now.Before(time.Unix(exp, 0)) ||
		time.Unix(authAt, 0).After(now.Add(time.Minute)) {
		return Claims{}, false
	}
	return Claims{TelegramID: id, AuthTime: time.Unix(authAt, 0), Version: version}, true
}

// ── bot-scoped sessions ────────────────────────────────────────────────────
//
// A one-time entry link (hub: /enter/<public id>) lets a person into ONE bot's
// panel on a device where they never logged in. What it leaves behind is not a
// login: a separate cookie, signed for a different purpose, that names the
// person AND the bot. Three things keep it from being more than that: its name
// differs from Name so Read never sees it; its MAC is over a purpose-tagged
// payload so it can never verify as a login cookie (nor the other way round);
// and it carries the bot, which the hub compares with the bot in the path.

// BotName is the bot-scoped cookie's name.
const BotName = "panel_bot_entry"

// BotTTL is how long a bot-scoped session lasts.
const BotTTL = 2 * time.Hour

const botPurpose = "bot-entry\x00"

// BotCookiePath is the only path the cookie is sent to.
func BotCookiePath(bot string) string { return "/bots/" + bot + "/" }

// IssueBot sets the bot-scoped cookie at session version 0.
func (m *Manager) IssueBot(w http.ResponseWriter, telegramID int64, bot string, now time.Time) {
	m.IssueBotVersion(w, telegramID, bot, 0, now)
}

// IssueBotVersion sets the bot-scoped cookie carrying the session version,
// so logout / password change / access removal (which bump the version)
// kill this cookie too, even on a shared device (A-02).
func (m *Manager) IssueBotVersion(w http.ResponseWriter, telegramID int64, bot string, version int64, now time.Time) {
	exp := now.Add(BotTTL)
	payload := strconv.FormatInt(telegramID, 10) + "." + bot + "." + strconv.FormatInt(exp.Unix(), 10) + "." +
		strconv.FormatInt(version, 10) + "." + rand.Text()
	http.SetCookie(w, &http.Cookie{
		Name:     BotName,
		Value:    payload + "." + m.sign(botPurpose+payload),
		Path:     BotCookiePath(bot),
		Expires:  exp,
		MaxAge:   int(BotTTL / time.Second),
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ReadBot returns the person a valid bot-scoped cookie names for exactly this
// bot, or 0. The caller still checks that the person owns the bot now.
func (m *Manager) ReadBot(r *http.Request, bot string, now time.Time) int64 {
	c, ok := m.ReadBotClaims(r, bot, now)
	if !ok {
		return 0
	}
	return c.TelegramID
}

// ReadBotClaims verifies the bot-scoped cookie and returns its version.
func (m *Manager) ReadBotClaims(r *http.Request, bot string, now time.Time) (Claims, bool) {
	c, err := r.Cookie(BotName)
	if err != nil {
		return Claims{}, false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 6 {
		return Claims{}, false
	}
	payload, proof := strings.Join(parts[:5], "."), parts[5]
	if subtle.ConstantTimeCompare([]byte(m.sign(botPurpose+payload)), []byte(proof)) != 1 {
		return Claims{}, false
	}
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(bot)) != 1 {
		return Claims{}, false
	}
	exp, err1 := strconv.ParseInt(parts[2], 10, 64)
	version, err2 := strconv.ParseInt(parts[3], 10, 64)
	id, err3 := strconv.ParseInt(parts[0], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || id <= 0 || version < 0 ||
		!now.Before(time.Unix(exp, 0)) {
		return Claims{}, false
	}
	return Claims{TelegramID: id, Version: version}, true
}
