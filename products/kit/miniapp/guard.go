package miniapp

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/mrjvadi/products/kit/ratelimit"
)

// The codes the guard refuses with.
const (
	CodeUnauthorized = "unauthorized"
	CodeRateLimited  = "rate_limited"
)

// Guard stands in front of a Mini App's API: a limit per address before
// anybody is known, the session, then a limit per user.
type Guard struct {
	Sessions *Sessions
	// Address limits by client address, User by signed-in user.
	Address, User *ratelimit.Limiter
	// Refuse writes a refusal; the product words it.
	Refuse func(w http.ResponseWriter, r *http.Request, status int, code string)
}

// Anonymous serves what needs no session, behind the limit per address.
func (g Guard) Anonymous(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.Address.Allow(ratelimit.ClientIP(r)) {
			g.Refuse(w, r, http.StatusTooManyRequests, CodeRateLimited)
			return
		}
		next(w, r)
	}
}

// Signed serves next with the user of the request's Bearer token.
func (g Guard) Signed(next func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return g.Anonymous(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			g.Refuse(w, r, http.StatusUnauthorized, CodeUnauthorized)
			return
		}
		user, err := g.Sessions.User(token)
		if err != nil {
			g.Refuse(w, r, http.StatusUnauthorized, CodeUnauthorized)
			return
		}
		if !g.User.Allow(userKey(user)) {
			g.Refuse(w, r, http.StatusTooManyRequests, CodeRateLimited)
			return
		}
		next(w, r, user)
	})
}

func userKey(user int64) string { return strconv.FormatInt(user, 10) }
