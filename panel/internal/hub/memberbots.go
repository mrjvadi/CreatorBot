package hub

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The member bots the platform counts joins with (panel/SPEC-PLATFORM-BOTS.md
// step 5). memberbotd keeps them; the hub adds who is asking and which
// campaigns are running. A token passes from the browser to memberbotd and is
// never logged, stored here or sent back.

// poolTime covers memberbotd asking Telegram about candidate chats.
const poolTime = 18 * time.Second

const poolCaller = "panel"

type poolHandler func(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPoolAdmin)

func (h *Hub) mountMemberBots() {
	const base = "/api/admin/member-bots"
	route := func(pattern string, fn poolHandler) {
		h.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id := h.user(r)
			pool, ok := h.cfg.Console.(console.MemberPoolAdmin)
			switch {
			case id == 0:
				fail(w, http.StatusUnauthorized, "login required")
			case !h.isOperator(r, id):
				fail(w, http.StatusForbidden, "not a platform admin")
			case r.Method != http.MethodGet && !h.sameOrigin(r):
				fail(w, http.StatusForbidden, "forbidden")
			case !ok:
				fail(w, http.StatusNotImplemented, "member bots are not available")
			default:
				ctx, cancel := context.WithTimeout(r.Context(), poolTime)
				defer cancel()
				fn(w, r.WithContext(ctx), id, pool)
			}
		})
	}
	route("GET "+base, func(w http.ResponseWriter, r *http.Request, _ int64, pool console.MemberPoolAdmin) {
		h.answer(w, func() (any, error) {
			v, err := pool.MemberBots(r.Context())
			if v.Bots == nil {
				v.Bots = []memberv1.PoolBot{}
			}
			return v, err
		})
	})
	route("POST "+base, func(w http.ResponseWriter, r *http.Request, id int64, pool console.MemberPoolAdmin) {
		var body struct {
			Token    string `json:"token"`
			Poster   bool   `json:"poster"`
			NoMember bool   `json:"no_member"`
		}
		if !decode(w, r, &body) {
			return
		}
		req := memberv1.PoolAddRequest{Caller: poolCaller, Actor: id, Token: body.Token, Poster: body.Poster, NoMember: body.NoMember}
		if req.Validate() != nil {
			failWith(w, http.StatusBadRequest, "that is not a bot token", "invalid_argument", memberv1.ReasonTokenRejected)
			return
		}
		h.answer(w, func() (any, error) { return pool.MemberBotAdd(r.Context(), req) })
	})
	route("POST "+base+"/{id}/test", h.memberBotTest)
	route("POST "+base+"/{id}/suggest", h.memberBotSuggest)
	route("GET "+base+"/{id}/removal", h.memberBotRemoval)
	route("POST "+base+"/{id}/remove", h.memberBotRemove)
	h.mountMemberPosters(base, route)
}

func poolBotID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "no such bot")
		return 0, false
	}
	return id, true
}

func (h *Hub) memberBotTest(w http.ResponseWriter, r *http.Request, id int64, pool console.MemberPoolAdmin) {
	if bot, ok := poolBotID(w, r); ok {
		h.answer(w, func() (any, error) {
			return pool.MemberBotTest(r.Context(), memberv1.PoolBotRequest{Caller: poolCaller, Actor: id, BotID: bot})
		})
	}
}

func (h *Hub) memberBotSuggest(w http.ResponseWriter, r *http.Request, id int64, pool console.MemberPoolAdmin) {
	bot, ok := poolBotID(w, r)
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !ok || !decode(w, r, &body) {
		return
	}
	h.answer(w, func() (any, error) {
		return pool.MemberBotSuggest(r.Context(), memberv1.PoolSuggestRequest{Caller: poolCaller, Actor: id, BotID: bot, On: body.Enabled})
	})
}

// removalView is what removing a bot would lose, with campaigns by name.
type removalView struct {
	Chats             int      `json:"chats"`
	Campaigns         []string `json:"campaigns"`
	CampaignsChecked  bool     `json:"campaigns_checked"`
	LockChats         int      `json:"lock_chats"`
	PublisherChannels int      `json:"publisher_channels"`
	Unchecked         int      `json:"unchecked"`
}

// runningChats are the chats of campaigns that run or may resume, with their
// titles. checked is false when ads cannot say.
func (h *Hub) runningChats(ctx context.Context) (chats []int64, titles map[int64]string, checked bool) {
	chats, titles = []int64{}, map[int64]string{}
	if h.cfg.Ads == nil {
		return chats, titles, false
	}
	list, err := h.cfg.Ads.Campaigns(ctx)
	if err != nil {
		h.log.Warn("member bot removal: campaigns unknown", "err", err)
		return chats, titles, false
	}
	for _, c := range list.Items {
		if c.ChatID == 0 || (c.State != "active" && c.State != "paused") || slices.Contains(chats, c.ChatID) {
			continue
		}
		if len(chats) == memberv1.MaxCampaignChats {
			return chats, titles, false
		}
		chats = append(chats, c.ChatID)
		titles[c.ChatID] = c.Title
	}
	return chats, titles, true
}

func (h *Hub) memberBotRemoval(w http.ResponseWriter, r *http.Request, id int64, pool console.MemberPoolAdmin) {
	bot, ok := poolBotID(w, r)
	if !ok {
		return
	}
	chats, titles, checked := h.runningChats(r.Context())
	p, err := pool.MemberBotPreview(r.Context(), memberv1.PoolRemoveRequest{Caller: poolCaller, Actor: id, BotID: bot, CampaignChats: chats})
	if err != nil {
		h.failFrom(w, err)
		return
	}
	view := removalView{Chats: p.Risk.Chats, Campaigns: []string{}, CampaignsChecked: checked,
		LockChats: p.Risk.LockChats, PublisherChannels: p.Risk.PublisherChannels, Unchecked: p.Risk.Unchecked}
	for _, chat := range p.Risk.CampaignChats {
		view.Campaigns = append(view.Campaigns, titles[chat])
	}
	reply(w, http.StatusOK, view)
}

func (h *Hub) memberBotRemove(w http.ResponseWriter, r *http.Request, id int64, pool console.MemberPoolAdmin) {
	bot, ok := poolBotID(w, r)
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !ok || !decode(w, r, &body) {
		return
	}
	chats, _, _ := h.runningChats(r.Context())
	h.answer(w, func() (any, error) {
		return pool.MemberBotRemove(r.Context(), memberv1.PoolRemoveRequest{
			Caller: poolCaller, Actor: id, BotID: bot, CampaignChats: chats, Confirm: body.Confirm,
		})
	})
}
