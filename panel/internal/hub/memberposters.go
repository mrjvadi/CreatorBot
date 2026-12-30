package hub

import (
	"net/http"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The poster role of the pool's bots (platformbots/SPEC-TOKENS-HELPER-EMOJI.md
// part B): what a bot is for, checking again what it may send, and the
// platform switch of posting through helpers.

type posterHandler func(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPosterAdmin)

// mountMemberPosters adds the routes behind the same checks as the pool's.
func (h *Hub) mountMemberPosters(base string, route func(string, poolHandler)) {
	poster := func(pattern string, fn posterHandler) {
		route(pattern, func(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPoolAdmin) {
			p, ok := pool.(console.MemberPosterAdmin)
			if !ok {
				fail(w, http.StatusNotImplemented, "helper bots are not available")
				return
			}
			fn(w, r, actor, p)
		})
	}
	poster("POST "+base+"/{id}/roles", h.memberBotRoles)
	poster("POST "+base+"/{id}/probe", h.memberBotProbe)
	poster("POST "+base+"/poster", h.memberPosterSwitch)
}

func (h *Hub) memberBotRoles(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPosterAdmin) {
	bot, ok := poolBotID(w, r)
	var body struct {
		Member bool `json:"member"`
		Poster bool `json:"poster"`
	}
	if !ok || !decode(w, r, &body) {
		return
	}
	req := memberv1.PoolRolesRequest{Caller: poolCaller, Actor: actor, BotID: bot, Member: body.Member, Poster: body.Poster}
	if req.Validate() != nil {
		failWith(w, http.StatusBadRequest, "a bot needs at least one role", "invalid_argument", "")
		return
	}
	h.answer(w, func() (any, error) { return pool.MemberBotRoles(r.Context(), req) })
}

func (h *Hub) memberBotProbe(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPosterAdmin) {
	if bot, ok := poolBotID(w, r); ok {
		h.answer(w, func() (any, error) {
			return pool.MemberBotProbe(r.Context(), memberv1.PoolBotRequest{Caller: poolCaller, Actor: actor, BotID: bot})
		})
	}
}

func (h *Hub) memberPosterSwitch(w http.ResponseWriter, r *http.Request, actor int64, pool console.MemberPosterAdmin) {
	var body struct {
		On bool `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	h.answer(w, func() (any, error) {
		return pool.MemberPosterSwitch(r.Context(), memberv1.PoolPosterRequest{Caller: poolCaller, Actor: actor, On: body.On})
	})
}
