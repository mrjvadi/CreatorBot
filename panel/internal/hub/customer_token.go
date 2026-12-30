package hub

import (
	"errors"
	"net/http"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/telegram"
)

// «تعویض ربات»: the owner of a bot runs it under another Telegram token. Like
// the version choice: the person is the session's, never the body's; the
// request is same-origin only (mountConsole's guard); creator checks ownership
// and every other rule and the agent puts the old token back if the new one
// does not come up. The token is checked with Telegram's getMe here first (as at
// purchase) and is never logged, echoed or stored by the hub.

func (h *Hub) mountCustomerToken(need func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/instances/{id}/token", need(func(w http.ResponseWriter, r *http.Request, id int64) {
		h.customerToken(w, func(c console.CustomerToken) (any, error) {
			return c.InstanceToken(r.Context(), console.User(id), r.PathValue("id"))
		})
	}))
	h.mux.HandleFunc("POST /api/instances/{id}/token", need(h.setToken))
}

func (h *Hub) setToken(w http.ResponseWriter, r *http.Request, id int64) {
	var body struct {
		Token string `json:"token"`
		Key   string `json:"key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if !decode(w, r, &body) {
		return
	}
	body.Token = strings.TrimSpace(body.Token)
	switch {
	case body.Key == "" || len(body.Key) > 200:
		fail(w, http.StatusBadRequest, "key is required")
		return
	case !telegram.LooksLikeToken(body.Token):
		failWith(w, http.StatusBadRequest, "That does not look like a bot token", "invalid_argument", creatorv1.ReasonBadToken)
		return
	case h.cfg.Telegram == nil:
		fail(w, http.StatusServiceUnavailable, "token check is not configured")
		return
	}
	me, err := h.cfg.Telegram.GetMe(r.Context(), body.Token)
	if err != nil {
		var bad telegram.ErrBadToken
		if errors.As(err, &bad) {
			failWith(w, http.StatusBadRequest, "Telegram does not recognise this token", "invalid_argument", creatorv1.ReasonBadToken)
			return
		}
		h.log.Warn("telegram getMe", "err", err)
		failWith(w, http.StatusBadGateway, "Telegram could not be reached; try again", "unavailable", "")
		return
	}
	h.customerToken(w, func(c console.CustomerToken) (any, error) {
		v, err := c.SetInstanceToken(r.Context(), console.User(id), r.PathValue("id"), body.Token, me.Username, body.Key)
		if err != nil {
			// Creator never puts the token in a message; this keeps it that way
			// whatever a future change does.
			var e *errorsv1.Error
			if errors.As(err, &e) && strings.Contains(e.Message, body.Token) {
				err = errorsv1.New(e.Code, strings.ReplaceAll(e.Message, body.Token, "…")).WithReason(errorsv1.Reason(err))
			}
		}
		return v, err
	})
}

func (h *Hub) customerToken(w http.ResponseWriter, fn func(console.CustomerToken) (any, error)) {
	c, ok := h.cfg.Console.(console.CustomerToken)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "console is not configured")
		return
	}
	h.answer(w, func() (any, error) { return fn(c) })
}
