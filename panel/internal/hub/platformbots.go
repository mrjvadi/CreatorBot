package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The platform's own bots. Their settings live in the platformbots service;
// the hub lets a platform admin through to it under /platform-bots/<bot>/ with
// the same signed identity a product panel gets, for the instance
// "platform-<bot>" (no rented bot can have that id). The service checks its
// own admin list again.

const (
	platformPageSize    = 100
	platformImportBatch = 1000 // what platformbots accepts in one call
	platformImportMax   = 100_000
)

func platformInstance(bot string) string { return "platform-" + bot }

func (h *Hub) mountPlatformBots() {
	h.mux.HandleFunc("GET /api/admin/platform-bots", h.operatorOnly(h.platformBots))
	h.mux.HandleFunc("POST /api/admin/platform-bots/{bot}/history", h.operatorOnly(h.platformHistory))
	h.mux.HandleFunc("/platform-bots/{bot}/", func(w http.ResponseWriter, r *http.Request) {
		if h.user(r) == 0 {
			if _, ok := h.requireLogin(w, r); !ok {
				return
			}
		}
		h.operatorOnly(h.platformProxy)(w, r)
	})
}

type platformBotView struct {
	Bot  string `json:"bot"`
	Path string `json:"path"`
}

func (h *Hub) platformBots(w http.ResponseWriter, _ *http.Request, _ int64) {
	items := []platformBotView{}
	for _, b := range pbotv1.Bots() {
		items = append(items, platformBotView{Bot: b, Path: "/platform-bots/" + b + "/"})
	}
	page := ""
	if h.cfg.AgentURL != nil {
		page = agentPages + "/"
	}
	reply(w, http.StatusOK, map[string]any{"configured": h.cfg.PlatformBotsURL != nil, "items": items, "agent_buttons": page})
}

// platformTarget is the service address for bot, or false with the answer
// written.
func (h *Hub) platformTarget(w http.ResponseWriter, bot string) (*url.URL, bool) {
	if !slices.Contains(pbotv1.Bots(), bot) {
		fail(w, http.StatusNotFound, "no such platform bot")
		return nil, false
	}
	if h.cfg.PlatformBotsURL == nil {
		fail(w, http.StatusServiceUnavailable, "platform bots are not configured")
		return nil, false
	}
	return h.cfg.PlatformBotsURL, true
}

func (h *Hub) platformProxy(w http.ResponseWriter, r *http.Request, operator int64) {
	bot := r.PathValue("bot")
	target, ok := h.platformTarget(w, bot)
	if !ok {
		return
	}
	prefix := "/platform-bots/" + bot
	h.proxySigned(w, r, operator, signedService{
		name: "platformbots/" + bot, target: target, instance: platformInstance(bot),
		path: "/b/" + bot + strings.TrimPrefix(r.URL.Path, prefix), prefix: prefix,
		down: "the platform bots service is not reachable right now",
	})
}

// platformHistory copies into platformbots the people the platform already
// knows used a bot before it reported its users itself. They are kept apart
// there: history does not mean the bot can reach them.
func (h *Hub) platformHistory(w http.ResponseWriter, r *http.Request, operator int64) {
	bot := r.PathValue("bot")
	target, ok := h.platformTarget(w, bot)
	if !ok {
		return
	}
	users, err := h.historyUsers(r.Context(), bot)
	if errors.Is(err, errNoHistory) {
		fail(w, http.StatusServiceUnavailable, "the history of this bot is not available here")
		return
	}
	if err != nil {
		h.failFrom(w, err)
		return
	}
	added := 0
	for batch := range slices.Chunk(users, platformImportBatch) {
		n, err := h.sendHistory(r.Context(), target, bot, operator, batch)
		if err != nil {
			h.log.Warn("import platform bot history", "bot", bot, "err", err)
			fail(w, http.StatusBadGateway, "the platform bots service is not reachable right now")
			return
		}
		added += n
	}
	reply(w, http.StatusOK, map[string]any{"found": len(users), "added": added})
}

var errNoHistory = errors.New("no source for this bot's history")

// pastUser is one person from the platform's records; the times are zero when
// the records do not say.
type pastUser struct {
	ID    int64     `json:"id"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

// historyUsers lists people by Telegram id: everyone creator knows for the creator and
// wallet bots, the advertisers for the ads bot.
func (h *Hub) historyUsers(ctx context.Context, bot string) ([]pastUser, error) {
	var out []pastUser
	seen := map[int64]bool{}
	add := func(user string, first, last time.Time) {
		rest, ok := strings.CutPrefix(user, "user:")
		id, err := strconv.ParseInt(rest, 10, 64)
		if ok && err == nil && id > 0 && !seen[id] && len(out) < platformImportMax {
			seen[id] = true
			out = append(out, pastUser{id, first, last})
		}
	}
	if bot == pbotv1.Ads {
		if h.cfg.Ads == nil {
			return nil, errNoHistory
		}
		list, err := h.cfg.Ads.Campaigns(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range list.Items {
			add(c.Advertiser, time.Time{}, time.Time{})
		}
		return out, nil
	}
	admin, ok := h.cfg.Console.(console.AdminUsers)
	if !ok {
		return nil, errNoHistory
	}
	for offset := 0; offset < platformImportMax; {
		page, err := admin.AdminUsers(ctx, console.AdminQuery{Limit: platformPageSize, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, u := range page.Items {
			add(u.User, u.FirstActivity, u.LastActivity)
		}
		offset += len(page.Items)
		if len(page.Items) == 0 || offset >= page.Total {
			break
		}
	}
	return out, nil
}

func (h *Hub) sendHistory(ctx context.Context, target *url.URL, bot string, operator int64, users []pastUser) (int, error) {
	body, err := json.Marshal(map[string]any{"users": users})
	if err != nil {
		return 0, err
	}
	token, err := h.serviceToken(platformInstance(bot), operator)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.JoinPath("b", bot, "api", "history").String(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelv1.HeaderIdentity, token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("platformbots answered %d", res.StatusCode)
	}
	var out struct {
		Added int `json:"added"`
	}
	return out.Added, json.NewDecoder(res.Body).Decode(&out)
}
