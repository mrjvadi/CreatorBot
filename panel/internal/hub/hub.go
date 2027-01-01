// Package hub is the one public door to every rented product's settings.
//
// It does three things and nothing else: logs a person in with Telegram,
// shows them the bots they administer, and proxies /bots/<instance>/... to
// that instance's admin address with a signed identity token (panel/v1). It
// renders no product's settings and knows no product's schema; a new product
// with an admin address appears here with no change to this code.
//
// The hub's own pages are a small React app (web/, built into dist/ and
// embedded here) over a JSON API under /api. The product's pages come
// through the proxy untouched: each product ships its own app, served
// relative to its prefix, so the hub neither rewrites HTML nor knows what a
// product's settings look like.
//
// # What the proxy must get right
//
// The identity header is the whole authorization on the far side. So:
//
//   - it is set fresh on every request, and any X-Panel-* header the browser
//     sent is stripped first, so a client cannot supply its own;
//   - a request is proxied only for a logged-in person the directory lists
//     for that instance, so the token is never minted for a stranger;
//   - state-changing requests must come from this origin, so a page elsewhere
//     cannot make a logged-in browser submit a form through the proxy. The
//     Lax cookie already blocks cross-site POSTs; the Origin check is the
//     belt to that suspender.
package hub

import (
	"context"
	"crypto/ed25519"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/spa"

	"github.com/mrjvadi/panel/internal/auth"
	"github.com/mrjvadi/panel/internal/baseprog"
	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/directory"
	"github.com/mrjvadi/panel/internal/loginlink"
	"github.com/mrjvadi/panel/internal/session"
	"github.com/mrjvadi/panel/internal/telegram"
)

//go:embed dist
var dist embed.FS

// Config is what the hub needs.
type Config struct {
	BaseProgDiscovery func(context.Context) ([]baseprog.Service, error)
	BaseProgAdminURL  string
	// PlatformBotsURL is the platformbots service (PLATFORMBOTS_ADMIN_URL); nil
	// leaves the platform bots pages off.
	PlatformBotsURL *url.URL

	// AgentURL is the nilagent service (NILAGENT_ADMIN_URL); nil shows the
	// agent pages as not configured.
	AgentURL *url.URL
	// BaseProg is the gateway to the baseProg bus, and ServiceKeys turns
	// {{service.key}} into text over it. Both nil (tests, no BASEPROG_NATS_URL)
	// give a gateway with no connection: the guide works, calls answer 503.
	BaseProg    *baseprog.Gateway
	ServiceKeys *baseprog.Resolver
	// PublicAPIBase is the address customers call, e.g. https://api.example.com/api/v1.
	// Empty means PublicURL + "/api/v1".
	PublicAPIBase string
	// PublicURL is where this hub is reached, e.g. https://panel.example.com.
	// Used for the Login Widget's callback and the Origin check.
	PublicURL string

	// BotToken and BotUsername are the hub's own bot, which the Login Widget
	// is tied to. This bot does nothing but lend its identity to the login.
	BotToken    string
	BotUsername string
	// Bot, when set, is that bot as it is now: the operator may change its
	// token while the hub runs. BotToken and BotUsername are what it started on.
	Bot func() (token, username string)

	// Key signs identity tokens. The private half of productv1.EnvPlatformKey.
	Key ed25519.PrivateKey

	// Console is creator and the wallet, for the customer console and the
	// platform admin. Nil disables those endpoints (the hub still proxies).
	Console console.Console

	// Ads is the ads service (category, earnings, campaigns). Nil disables
	// those endpoints; the console works without them.
	Ads console.Ads

	// Creatives serves the banner pictures of view campaigns at /m/ads/.
	// Nil disables that route.
	Creatives CreativeSource

	// Telegram checks a new bot's token before it is bought.
	Telegram telegram.Checker

	// Admins are the Telegram ids allowed on /api/admin/*. A person, not a
	// service: creator knows services, the hub knows people.
	Admins []int64
	// RefundAdmins are the owners who may refund (PANEL_REFUND_ADMINS). Empty
	// means nobody can.
	RefundAdmins []int64
	// UserPanelOperators may request an audited read-only customer panel grant.
	UserPanelOperators []int64

	// Links enables the one-time login link (the fallback for a broken
	// Login Widget): GET /auth/link. Nil disables it. The hub bot's poller
	// that hands the links out is wired in cmd/paneld, not here.
	Links     *loginlink.Service
	PanelAuth authStore

	// LoginEvents reports every sign-in outcome to monitord
	// (LAW-MONITOR-02). Nil leaves logins working and logs each unreported
	// event; production wires it to the console client.
	LoginEvents func(ctx context.Context, e monitorv1.LoginEvent) error

	// TonDepositAddress is where customers send TON for a wallet top-up
	// (TON_DEPOSIT_ADDRESS). Empty means the flow is off and the app says so.
	TonDepositAddress string

	// WalletBotUsername, CreatorBotUsername and AdsBotUsername are the public
	// usernames of the three Telegram bots the app links to (WALLET_BOT_USERNAME,
	// CREATOR_BOT_USERNAME, ADS_BOT_USERNAME). Empty means no link to that bot.
	WalletBotUsername  string
	CreatorBotUsername string
	AdsBotUsername     string
	// Live, when set, gives a platform bot's @username as it is now; "" leaves
	// the one above.
	Live func(bot string) string

	// TGAccountOwners are the Telegram ids allowed to manage Telegram user
	// accounts (TG_ACCOUNTS_OWNERS). They must also be in Admins. Empty turns
	// the feature off for everyone.
	TGAccountOwners []int64

	// AIProducts overrides which products can be switched on for AI. Nil uses
	// defaultAIProducts (ai.go).
	AIProducts []string
}

// Hub is the server.
type Hub struct {
	cfg          Config
	sessions     *session.Manager
	dir          directory.Directory
	now          func() time.Time
	log          *slog.Logger
	mux          *routes
	app          *spa.Handler
	origin       string
	tg           tgLimiter
	passwordWork chan struct{}
	media        mediaLimiter
	aiLocks      [32]sync.Mutex

	offerMu     sync.Mutex
	offerLimits map[string]offerLimit

	discMu    sync.Mutex
	discItems []baseprog.Service
	discAt    time.Time
	discOK    bool
}

// New wires the hub.
func New(cfg Config, sessions *session.Manager, dir directory.Directory, now func() time.Time, log *slog.Logger) (*Hub, error) {
	switch {
	case cfg.PublicURL == "" || cfg.BotToken == "" || cfg.BotUsername == "":
		return nil, fmt.Errorf("hub: public url, bot token and bot username are required")
	case len(cfg.Key) != ed25519.PrivateKeySize:
		return nil, fmt.Errorf("hub: a platform private key is required")
	case sessions == nil || dir == nil:
		return nil, fmt.Errorf("hub: sessions and a directory are required")
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("hub: public url %q is not a URL", cfg.PublicURL)
	}
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, fmt.Errorf("hub: embedded app: %w", err)
	}
	app, err := spa.New(sub)
	if err != nil {
		return nil, fmt.Errorf("hub: %w", err)
	}

	if cfg.BaseProg == nil {
		cfg.BaseProg = baseprog.NewGateway(nil, cfg.BaseProgDiscovery)
	}
	if cfg.ServiceKeys == nil {
		var ks baseprog.KeyStore
		if ts, ok := cfg.PanelAuth.(baseprog.KeyStore); ok && cfg.PanelAuth != nil {
			ks = ts
		}
		cfg.ServiceKeys = baseprog.NewResolver(cfg.BaseProg, ks)
	}

	h := &Hub{cfg: cfg, sessions: sessions, dir: dir, now: now, log: log, mux: &routes{ServeMux: http.NewServeMux()},
		app: app, passwordWork: make(chan struct{}, 4), origin: u.Scheme + "://" + u.Host}

	// API.
	h.mux.HandleFunc("GET /api/config", h.config)
	h.mux.HandleFunc("GET /api/me", h.me)
	h.mux.HandleFunc("GET /api/bots", h.bots)
	h.mux.HandleFunc("POST /api/logout", h.logout)
	h.mountConsole()
	h.mountAdsMedia()
	h.mountServices()
	h.mountPlatformBots()
	h.mountAgent()
	h.mountMemberBots()
	h.mountBotTokens()
	h.mountAccess()
	h.mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "no such endpoint") })

	// Login and jumps.
	h.mux.HandleFunc("GET /auth/telegram", h.authTelegram)
	h.mux.HandleFunc("GET /auth/link", h.authLink)
	h.mux.HandleFunc("POST /auth/creator-login", h.creatorLogin)
	h.mux.HandleFunc("POST /auth/password-enroll", h.passwordEnroll)
	h.mux.HandleFunc("POST /auth/password", h.passwordLogin)
	h.mux.HandleFunc("POST /auth/enter", h.enterBot)
	h.mux.HandleFunc("GET /go/{instance}", h.jump)

	// Products.
	h.mux.HandleFunc("/bots/{instance}/", h.proxy)

	// The app: its routes and its assets. Anything else is a 404, not a
	// page — an unknown path under a login-holding site should say so. The
	// app routes by hash below these, so the list is short and stable.
	h.mux.Handle("GET /{$}", app)
	for _, p := range []string{"/muse", "/login", "/app", "/app/{rest...}", "/enter/{ref}"} {
		h.mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path = "/"
			app.ServeHTTP(w, r)
		})
	}
	h.mux.Handle("GET /assets/", app)
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	return h, nil
}

// ServeHTTP dispatches.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Customer API calls name bots by public id (publicid.go); the operator's
	// /api/admin/ keeps the internal ids.
	// The token API (/api/v1/) is not a customer-console call: it carries no
	// session and nothing in it names a bot, so it skips the id translation.
	if strings.HasPrefix(r.URL.Path, "/api/v1/") {
		h.mux.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/admin/") {
		h.serveCustomerAPI(w, r)
		return
	}
	// The pattern is the one the mux will run, so what is checked is what runs.
	if _, pattern := h.mux.Handler(r); operatorRoute(pattern) {
		h.gate(w, r, pattern)
		return
	}
	h.mux.ServeHTTP(w, r)
}

// loginBot is the bot the Login Widget is tied to, as it is now. A token it
// replaced is not accepted: one that leaked could sign anybody in.
func (h *Hub) loginBot() (token, username string) {
	if h.cfg.Bot == nil {
		return h.cfg.BotToken, h.cfg.BotUsername
	}
	return h.cfg.Bot()
}

// ── login ──────────────────────────────────────────────────────────────────

// authTelegram is the widget's callback.
func (h *Hub) authTelegram(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	next := q.Get("next")
	q.Del("next") // ours, not Telegram's; not part of what was signed
	token, _ := h.loginBot()
	login, err := auth.Verify(token, q, h.now())
	if err != nil {
		h.log.Info("login refused", "err", err)
		// Nobody is named: the claimed identity was not verified.
		h.loginFailed(monitorv1.LoginTelegram, authReason(err), 0, "")
		http.Error(w, "login could not be verified", http.StatusForbidden)
		return
	}
	h.sessions.Issue(w, login.TelegramID, h.now())
	h.loginOK(monitorv1.LoginTelegram, login.TelegramID, login.FirstName, login.Username, "")
	if !safeNext(next) {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// authLink redeems a one-time login link from the hub bot. Every failure goes
// to /login?error=<code> (stable, the web app renders it):
//
//	link_invalid  malformed, tampered or not from this hub
//	link_expired  older than LOGIN_LINK_TTL
//	link_used     already redeemed
func (h *Hub) authLink(w http.ResponseWriter, r *http.Request) {
	// The token is a credential: keep it out of Referer and caches.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	fail := func(code string) {
		http.Redirect(w, r, "/login?error="+code, http.StatusSeeOther)
	}
	if h.cfg.Links == nil {
		h.loginFailed(monitorv1.LoginLink, monitorv1.LoginReasonInvalidLink, 0, "")
		fail("link_invalid")
		return
	}
	id, err := h.cfg.Links.Redeem(q.Get("t"))
	switch {
	case errors.Is(err, loginlink.ErrExpired):
		h.loginFailed(monitorv1.LoginLink, monitorv1.LoginReasonExpired, 0, "")
		fail("link_expired")
		return
	case errors.Is(err, loginlink.ErrUsed):
		h.loginFailed(monitorv1.LoginLink, monitorv1.LoginReasonUsed, 0, "")
		fail("link_used")
		return
	case err != nil:
		h.loginFailed(monitorv1.LoginLink, monitorv1.LoginReasonInvalidLink, 0, "")
		fail("link_invalid")
		return
	}
	h.sessions.Issue(w, id, h.now())
	h.loginOK(monitorv1.LoginLink, id, "", "", "")
	next := q.Get("next")
	if !safeNext(next) {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (h *Hub) logout(w http.ResponseWriter, r *http.Request) {
	if !h.sameOrigin(r) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	h.sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

// safeNext allows only paths on this site: an open redirect is how a login
// page becomes a phishing page.
func safeNext(next string) bool {
	return strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") && !strings.Contains(next, "\\")
}

func (h *Hub) user(r *http.Request) int64 { return h.sessions.Read(r, h.now()) }

// requireLogin answers a request from a logged-out browser. A navigation is
// sent to the login page and back; a script's fetch gets a 401 it can show,
// because redirecting a fetch to an HTML page is a JSON parse error, not a
// login.
func (h *Hub) requireLogin(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id := h.user(r)
	if id != 0 {
		return id, true
	}
	if isNavigation(r) {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	} else {
		fail(w, http.StatusUnauthorized, "login required")
	}
	return 0, false
}

func isNavigation(r *http.Request) bool {
	if m := r.Header.Get("Sec-Fetch-Mode"); m != "" {
		return m == "navigate"
	}
	// Older browsers: a navigation accepts HTML; a fetch usually does not.
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// ── api ────────────────────────────────────────────────────────────────────

type configView struct {
	BotUsername string `json:"bot_username"`
	PublicURL   string `json:"public_url"`
	// HubBotUsername and LoginLink drive the login fallback: when LoginLink
	// is true the login page may offer t.me/<HubBotUsername>?start=login.
	HubBotUsername string `json:"hub_bot_username,omitempty"`
	LoginLink      bool   `json:"login_link"`
	PasswordLogin  bool   `json:"password_login,omitempty"`
	// EntryLink: one-time links into one bot's panel can be made (needs the
	// panel-auth store). The app hides the button otherwise.
	EntryLink bool `json:"entry_link,omitempty"`
	// TonDepositAddress: the platform's TON wallet for top-ups; omitted when
	// not configured.
	TonDepositAddress string `json:"ton_deposit_address,omitempty"`
	// The three bots the app links to; each omitted when not configured.
	WalletBotUsername  string `json:"wallet_bot_username,omitempty"`
	CreatorBotUsername string `json:"creator_bot_username,omitempty"`
	AdsBotUsername     string `json:"ads_bot_username,omitempty"`
	// AIProducts: whose bot pages show the AI tab.
	AIProducts []string `json:"ai_products"`
}

type meView struct {
	BaseProg   bool  `json:"baseprog,omitempty"`
	TelegramID int64 `json:"telegram_id"`
	Admin      bool  `json:"admin"`
	// Permissions is what this person may do on the operator pages.
	Permissions []string `json:"permissions,omitempty"`
	Console     bool     `json:"console"` // whether the customer console is configured
	Ads         bool     `json:"ads"`     // whether the ads service is reachable
	// TGAccounts: this session may open the Telegram accounts page (owner,
	// and the feature is on). The nav entry follows it.
	TGAccounts bool `json:"tg_accounts"`
}

type botView struct {
	Instance string `json:"instance"`
	Product  string `json:"product"`
	Title    string `json:"title"`
}

func (h *Hub) config(w http.ResponseWriter, _ *http.Request) {
	_, username := h.loginBot()
	v := configView{BotUsername: username, PublicURL: h.cfg.PublicURL, TonDepositAddress: h.cfg.TonDepositAddress,
		PasswordLogin: h.cfg.PanelAuth != nil, EntryLink: h.cfg.PanelAuth != nil, WalletBotUsername: h.botName(pbotv1.Wallet, h.cfg.WalletBotUsername), CreatorBotUsername: h.botName(pbotv1.Creator, h.cfg.CreatorBotUsername), AdsBotUsername: h.botName(pbotv1.Ads, h.cfg.AdsBotUsername), AIProducts: h.aiProducts()}
	if h.cfg.Links != nil {
		v.HubBotUsername, v.LoginLink = username, true
	}
	reply(w, http.StatusOK, v)
}

func (h *Hub) me(w http.ResponseWriter, r *http.Request) {
	id := h.user(r)
	if id == 0 {
		fail(w, http.StatusUnauthorized, "login required")
		return
	}
	held := h.permissions(r.Context(), id)
	reply(w, http.StatusOK, meView{Permissions: held, BaseProg: slices.Contains(held, creatorv1.PermMonitoring) && (h.cfg.BaseProgDiscovery != nil || h.cfg.BaseProgAdminURL != ""), TelegramID: id, Admin: len(held) > 0, Console: h.cfg.Console != nil, Ads: h.cfg.Ads != nil, TGAccounts: h.tgEnabled() && h.isTGOwner(id)})
}

func (h *Hub) bots(w http.ResponseWriter, r *http.Request) {
	id := h.user(r)
	if id == 0 {
		fail(w, http.StatusUnauthorized, "login required")
		return
	}
	bots, err := h.dir.BotsFor(r.Context(), id)
	if err != nil {
		h.log.Error("directory", "err", err)
		fail(w, http.StatusInternalServerError, "could not list bots")
		return
	}
	// The admin address is internal; the browser is given the prefix only.
	out := make([]botView, 0, len(bots))
	for _, b := range bots {
		out = append(out, botView{Instance: b.Instance, Product: b.Product, Title: b.Title})
	}
	reply(w, http.StatusOK, out)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"error": msg})
}

// jump is the target of a bot's /panel link: straight to that bot, via login
// if needed. A person who is logged in and owns the bot is sent to its public
// (uuid) address; anyone else gets exactly what they always got, the old-form
// address, whose proxy answers (login, or not found).
func (h *Hub) jump(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("instance")
	if id := h.user(r); id != 0 && !isPublicID(ref) {
		if bot, ok, err := h.dir.Bot(r.Context(), ref, id); err == nil && ok && bot.PublicID != "" {
			ref = bot.PublicID
		}
	}
	http.Redirect(w, r, panelv1.PathFor(ref)+"/", http.StatusSeeOther)
}

// ── proxy ──────────────────────────────────────────────────────────────────

func (h *Hub) proxy(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("instance") // what the browser named: a public uuid, or an old internal id
	// Two ways in: the normal login, or the bot-scoped session an entry link
	// leaves behind. Neither is trusted beyond a fresh ownership check below.
	login := h.user(r)
	scoped := int64(0)
	if isPublicID(ref) {
		scoped = h.sessions.ReadBot(r, ref, h.now())
	}
	if login == 0 && scoped == 0 {
		if _, ok := h.requireLogin(w, r); !ok {
			return
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !h.sameOrigin(r) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}

	var (
		id       int64
		instance string
		bot      directory.Bot
		allowed  bool
	)
	for _, cand := range []int64{login, scoped} {
		if cand == 0 {
			continue
		}
		in, found := h.resolveBot(r.Context(), cand, ref)
		if !found {
			continue
		}
		b, ok, err := h.dir.Bot(r.Context(), in, cand)
		if err != nil {
			h.log.Error("directory", "err", err)
			fail(w, http.StatusInternalServerError, "could not look up bot")
			return
		}
		if ok {
			id, instance, bot, allowed = cand, in, b, true
			break
		}
	}
	if !allowed {
		// Fall through to the operator grant below (login only, old-form
		// address only), or to the not-found answer.
		id, instance = login, ref
	}

	// An old-form address the person owns: send a navigation to the uuid
	// address (same path and query); everything else (assets, API calls from
	// a tab opened before the change, sockets) is served as before.
	if allowed && !isPublicID(ref) && bot.PublicID != "" && id == login &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		r.Header.Get("Upgrade") == "" && isNavigation(r) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, publicBotURL(r, bot.PublicID), http.StatusFound)
		return
	}

	actor := id
	if !allowed && login != 0 && id == login && h.canOpenUserPanel(id) && r.Header.Get("Upgrade") == "" &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) && !isPublicID(ref) {
		if c, ok := h.cfg.Console.(console.AdminUsers); ok {
			grant, err := c.AdminUserPanel(r.Context(), creatorv1.AdminUserPanelRequest{
				Operator: console.User(id), Session: panelSession(r), Instance: instance,
			})
			if err != nil && errorsv1.CodeOf(err) != errorsv1.CodeNotFound {
				h.log.Warn("operator panel authorization failed", "operator", id, "instance", instance, "err", err)
			}
			if err == nil {
				owner, _ := strconv.ParseInt(strings.TrimPrefix(grant.User, "user:"), 10, 64)
				if owner > 0 && grant.AdminURL != "" {
					actor, bot.AdminURL, allowed = owner, grant.AdminURL, true
				}
			}
		}
	}
	if !allowed {
		// Not "no such bot": that would confirm which instances exist.
		http.NotFound(w, r)
		return
	}
	target, err := url.Parse(bot.AdminURL)
	if err != nil {
		fail(w, http.StatusBadGateway, "bot has no admin address")
		return
	}

	prefix := panelv1.PathFor(ref) // the public path the browser used
	statusSocket := r.URL.Path == prefix+"/api/status/ws"
	if statusSocket && r.Header.Get("Origin") != h.origin {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	now := h.now()
	token, err := panelv1.Sign(h.cfg.Key, panelv1.Identity{
		Instance: instance, TelegramID: actor, IssuedAt: now, ExpiresAt: now.Add(panelv1.TokenTTL),
	})
	if err != nil {
		h.log.Error("sign identity", "err", err)
		fail(w, http.StatusInternalServerError, "could not sign")
		return
	}

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			if pr.Out.URL.Path == "" {
				pr.Out.URL.Path = "/"
			}
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			// Whatever the browser sent under our names is discarded before
			// ours are set. A client must not be able to choose its identity.
			for name := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-panel-") {
					pr.Out.Header.Del(name)
				}
			}
			pr.Out.Header.Set(panelv1.HeaderIdentity, token)
			pr.Out.Header.Set(panelv1.HeaderPrefix, prefix)
			// The session cookie is ours, not the product's.
			pr.Out.Header.Del("Cookie")
			if statusSocket {
				// The browser origin was checked above. The product sees the
				// internal upstream host and verifies the signed identity.
				pr.Out.Header.Del("Origin")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Cookies from the product are not passed to the browser: it has
			// none to set, and one that did would be scoped to our site.
			resp.Header.Del("Set-Cookie")
			if actor != id {
				resp.Header.Set("Cache-Control", "no-store")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			h.log.Warn("proxy", "instance", instance, "err", err)
			fail(w, http.StatusBadGateway, "the bot's settings are not reachable right now")
		},
	}
	rp.ServeHTTP(w, r)
}

// sameOrigin checks a state-changing request came from this site.
func (h *Hub) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Older browsers omit Origin on same-origin POSTs; fall back to
		// Referer, and refuse if neither says anything.
		ref, err := url.Parse(r.Header.Get("Referer"))
		if err != nil || ref.Host == "" {
			return false
		}
		origin = ref.Scheme + "://" + ref.Host
	}
	return origin == h.origin
}

// authReason maps a widget refusal to the fixed monitoring reason list.
func authReason(err error) string {
	switch {
	case errors.Is(err, auth.ErrExpired):
		return monitorv1.LoginReasonExpired
	case errors.Is(err, auth.ErrBadID):
		return monitorv1.LoginReasonBadRequest
	default:
		return monitorv1.LoginReasonUnverified
	}
}
