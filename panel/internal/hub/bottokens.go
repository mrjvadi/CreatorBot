package hub

import (
	"net/http"
	"slices"
	"strings"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

// The tokens of the platform's own bots. platformbots keeps them; the hub lets
// an owner through to it with the signed identity of the instance
// "platform-tokens". A token passes from the browser to that service and is
// never logged, stored here or sent back.

const (
	botTokensRoute = "/api/admin/bot-tokens"
	tokensService  = "tokens"         // platformbots' path and instance of that page
	tokensBudget   = 20 * time.Second // the service asks Telegram and the pool
)

func (h *Hub) mountBotTokens() {
	for _, pattern := range []string{"GET " + botTokensRoute, "POST " + botTokensRoute + "/{bot}",
		"POST " + botTokensRoute + "/{bot}/check", "POST " + botTokensRoute + "/{bot}/back"} {
		h.mux.HandleFunc(pattern, h.operatorOnly(h.botTokens))
	}
}

func (h *Hub) botTokens(w http.ResponseWriter, r *http.Request, operator int64) {
	if bot := r.PathValue("bot"); bot != "" && !slices.Contains(pbotv1.TokenBots(), bot) {
		fail(w, http.StatusNotFound, "no such platform bot")
		return
	}
	if h.cfg.PlatformBotsURL == nil {
		fail(w, http.StatusServiceUnavailable, "platform bots are not configured")
		return
	}
	r, cancel := within(r, tokensBudget)
	defer cancel()
	h.proxySigned(w, r, operator, signedService{
		name: "platformbots/" + tokensService, target: h.cfg.PlatformBotsURL, instance: platformInstance(tokensService),
		path: "/" + tokensService + "/api/bots" + strings.TrimPrefix(r.URL.Path, botTokensRoute), prefix: botTokensRoute,
		down: "the platform bots service is not reachable right now",
	})
}

// botName is the username links to bot use now. A bot with none configured
// stays without links.
func (h *Hub) botName(bot, configured string) string {
	if configured != "" && h.cfg.Live != nil {
		if now := h.cfg.Live(bot); now != "" {
			return now
		}
	}
	return configured
}
