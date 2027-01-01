package hub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// One-time entry into ONE bot's panel, on any device, with no login.
//
// A permanent token in a URL would hand the bot to anyone who sees the link,
// so the link is: single use, ten minutes, token in the URL FRAGMENT (never
// sent to a server, never logged, a link preview cannot spend it), stored only
// as a SHA-256 in the panel-auth store next to the login links:
//
//	link:enter:<sha256(token)>  ->  "<telegram id>:<public id>"
//
// The entry page (/enter/<public id>, the app) posts the token to /auth/enter;
// on success the hub sets the bot-scoped cookie (session.IssueBot) and the page
// goes to /bots/<public id>/. That cookie opens that bot's panel and nothing
// else; the proxy re-checks ownership on every request.

const entryTTL = 10 * time.Minute

func entryKey(token string) (string, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(token) != 43 || len(raw) != 32 {
		return "", false
	}
	d := sha256.Sum256(raw)
	return "link:enter:" + hex.EncodeToString(d[:]), true
}

// entryLink makes the one-time link for the person's own bot. The bot is
// named by the path (the public id arrives already translated to the internal
// id, and only for this person's own bots).
func (h *Hub) entryLink(w http.ResponseWriter, r *http.Request, user int64) {
	w.Header().Set("Cache-Control", "no-store")
	if h.cfg.PanelAuth == nil {
		fail(w, http.StatusNotFound, "no such endpoint")
		return
	}
	uid := strconv.FormatInt(user, 10)
	if !h.authLimit(w, r, "entrylink:"+uid, 10, time.Minute) {
		return
	}
	bot, ok, err := h.dir.Bot(r.Context(), r.PathValue("id"), user)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not look up bot")
		return
	}
	if !ok || bot.PublicID == "" {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	key, _ := entryKey(token)
	if err := h.cfg.PanelAuth.Set(r.Context(), key, uid+":"+bot.PublicID, entryTTL); err != nil {
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"url":        strings.TrimRight(h.cfg.PublicURL, "/") + "/enter/" + bot.PublicID + "#" + token,
		"expires_in": int(entryTTL / time.Second),
	})
}

// enterBot redeems an entry token for the bot on the page. Every failure is
// the same 401 (expired, used, wrong bot, no longer yours): the page says
// "expired or already used".
func (h *Hub) enterBot(w http.ResponseWriter, r *http.Request) {
	var in authInput
	if !h.readAuth(w, r, "enter", &in) {
		return
	}
	bad := func(reason string, claimed int64) {
		h.loginFailed(monitorv1.LoginEntry, reason, claimed, in.Bot)
		fail(w, http.StatusUnauthorized, "invalid or expired link")
	}
	key, ok := entryKey(in.Token)
	if !ok || !isPublicID(in.Bot) {
		bad(monitorv1.LoginReasonInvalidLink, 0)
		return
	}
	value, err := h.cfg.PanelAuth.GetDel(r.Context(), key) // spent from here on, whatever follows
	if err != nil && !errors.Is(err, redisx.ErrNil) {
		h.loginFailed(monitorv1.LoginEntry, monitorv1.LoginReasonUnavailable, 0, in.Bot)
		fail(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	uid, bot, found := strings.Cut(value, ":")
	user, perr := strconv.ParseInt(uid, 10, 64)
	if !found || perr != nil || user <= 0 || bot != in.Bot {
		bad(monitorv1.LoginReasonInvalidLink, 0)
		return
	}
	// Still theirs?
	internal, ok := h.resolveBot(r.Context(), user, bot)
	if !ok {
		bad(monitorv1.LoginReasonWrongBot, user)
		return
	}
	if _, owns, err := h.dir.Bot(r.Context(), internal, user); err != nil || !owns {
		bad(monitorv1.LoginReasonWrongBot, user)
		return
	}
	h.sessions.IssueBot(w, user, bot, h.now())
	h.loginOK(monitorv1.LoginEntry, user, "", "", bot)
	w.WriteHeader(http.StatusNoContent)
}
