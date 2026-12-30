// Package session is the hub's login cookie: who this browser is, signed.
//
// The cookie holds the Telegram id and an expiry, HMAC-signed with a secret
// only the hub has. Nothing is stored server-side, so any hub replica can
// read a cookie any other issued, and there is nothing to leak from a
// database. What the cookie cannot do is be revoked before it expires — which
// is why it expires in hours, not weeks.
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

// Name is the cookie name.
const Name = "panel_session"

// TTL is how long a login lasts.
const TTL = 12 * time.Hour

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

// Issue sets a cookie for the user.
func (m *Manager) Issue(w http.ResponseWriter, telegramID int64, now time.Time) {
	exp := now.Add(TTL)
	payload := strconv.FormatInt(telegramID, 10) + "." + strconv.FormatInt(exp.Unix(), 10) + "." + rand.Text()
	http.SetCookie(w, &http.Cookie{
		Name:     Name,
		Value:    payload + "." + m.sign(payload),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   m.secure,
		// Lax, not Strict: Strict would drop the cookie on the jump from
		// Telegram's login redirect, and Lax still blocks the cross-site POST
		// that CSRF needs.
		SameSite: http.SameSiteLaxMode,
	})
}

// Clear logs out.
func (m *Manager) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: Name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: m.secure})
}

// Read returns the logged-in user, or 0.
func (m *Manager) Read(r *http.Request, now time.Time) int64 {
	c, err := r.Cookie(Name)
	if err != nil {
		return 0
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 && len(parts) != 4 {
		return 0
	}
	// Accept existing cookies until their normal expiry. New cookies have a
	// nonce so two logins in the same second cannot share a panel grant.
	payload, proof := strings.Join(parts[:len(parts)-1], "."), parts[len(parts)-1]
	if subtle.ConstantTimeCompare([]byte(m.sign(payload)), []byte(proof)) != 1 {
		return 0
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || !now.Before(time.Unix(exp, 0)) {
		return 0
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0
	}
	return id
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
const BotTTL = 12 * time.Hour

const botPurpose = "bot-entry\x00"

// BotCookiePath is the only path the cookie is sent to.
func BotCookiePath(bot string) string { return "/bots/" + bot + "/" }

// IssueBot sets the bot-scoped cookie for the user and bot (a public id).
func (m *Manager) IssueBot(w http.ResponseWriter, telegramID int64, bot string, now time.Time) {
	exp := now.Add(BotTTL)
	payload := strconv.FormatInt(telegramID, 10) + "." + bot + "." + strconv.FormatInt(exp.Unix(), 10) + "." + rand.Text()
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
	c, err := r.Cookie(BotName)
	if err != nil {
		return 0
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 5 {
		return 0
	}
	payload, proof := strings.Join(parts[:4], "."), parts[4]
	if subtle.ConstantTimeCompare([]byte(m.sign(botPurpose+payload)), []byte(proof)) != 1 {
		return 0
	}
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(bot)) != 1 {
		return 0
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || !now.Before(time.Unix(exp, 0)) {
		return 0
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}
