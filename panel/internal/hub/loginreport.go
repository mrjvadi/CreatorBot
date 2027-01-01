package hub

import (
	"context"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// LAW-MONITOR-02: every panel sign-in outcome is reported to monitord as a
// readable security event — a successful entry always, and every failed
// login with its reason. The event carries no token, password, code, hash
// or link value, and an unverified identity is never attributed (a claimed
// account id is marked claimed). Reporting runs off the response path with
// a short timeout: monitord being down must never break or slow a login,
// and a reporting failure is logged, never silent.

const loginReportTime = 5 * time.Second

// reportLogin sends one sign-in outcome. Nil LoginEvents (no bus) logs at
// debug level only: the panel still works, the deployment is missing its
// monitoring wiring and that is visible in the log line below at startup
// checks, not per login.
func (h *Hub) reportLogin(e monitorv1.LoginEvent) {
	if e.At.IsZero() {
		e.At = h.now()
	}
	if h.cfg.LoginEvents == nil {
		h.log.Warn("login event not reported: no monitoring wiring",
			"outcome", e.Outcome, "method", e.Method, "reason", e.Reason)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), loginReportTime)
		defer cancel()
		if err := h.cfg.LoginEvents(ctx, e); err != nil {
			h.log.Warn("login event not reported", "outcome", e.Outcome,
				"method", e.Method, "reason", e.Reason, "err", err)
		}
	}()
}

func (h *Hub) loginOK(method string, id int64, name, username, target string) {
	h.reportLogin(monitorv1.LoginEvent{
		Outcome: monitorv1.LoginSuccess, Method: method, TelegramID: id,
		Name: name, Username: username, Target: target,
	})
}

// loginFailed reports a refused sign-in. claimedID is the account the
// attempt named, 0 when nobody can be named; it is never presented as the
// verified person.
func (h *Hub) loginFailed(method, reason string, claimedID int64, target string) {
	e := monitorv1.LoginEvent{
		Outcome: monitorv1.LoginFailure, Method: method, Reason: reason, Target: target,
	}
	if claimedID > 0 {
		e.TelegramID, e.Claimed = claimedID, true
	}
	h.reportLogin(e)
}
