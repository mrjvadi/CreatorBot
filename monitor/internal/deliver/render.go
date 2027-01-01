package deliver

import (
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/creator"
)

// numbers are the arguments written in the language's digits.
var numbers = map[string]bool{"count": true, "id": true, "free": true, "telegram_id": true} //nolint:gochecknoglobals // never written

var stateWords = map[string]bool{"exited": true, "restarting": true, "down": true, "missing": true} //nolint:gochecknoglobals // never written

// Render is the message about an alert as it stands at now. LAW-MONITOR-02:
// plain words first — what happened, where, how often, what to do — and the
// raw error only as a short scrubbed technical detail.
func Render(p lang.Printer, a monitorv1.Alert, now time.Time) string {
	values := lang.V{}
	for k, v := range a.Args {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && numbers[k] {
			values[k] = int(n)
			continue
		}
		values[k] = botkit.Esc(v)
	}
	if state := a.Args["state"]; state != "" {
		if !stateWords[state] {
			state = "other"
		}
		values["state"] = p.T("state." + state)
	}
	if id := AboutBot(monitorv1.Alert{Kind: a.Kind, Args: map[string]string{"name": a.Args["instance"]}}); id != "" {
		n := creator.Named{Owner: a.Args["owner"]}
		if a.Args["name"] != id {
			n.Username = a.Args["name"]
		}
		values["who"] = Who(p, id, n)
	} else {
		values["who"] = ""
	}
	// Where, in the reader's words. A bot alert's name is the bot itself
	// (@username or instance id), never a service slug.
	switch a.Kind {
	case alert.KindService, alert.KindRestart:
		if a.Args["instance"] == "" {
			values["name"] = WhereName(p, a.Args["name"])
		}
	case alert.KindError, alert.KindSpike:
		values["source"] = WhereName(p, a.Args["source"])
		values["why"] = Why(p, a.Args["errkind"], a.Args["message"], a.Args["error"], a.Args["code"])
		values["message"] = botkit.Esc(Scrub(a.Args["message"]))
		if detail := Scrub(a.Args["error"]); detail != "" && detail != Scrub(a.Args["message"]) {
			values["detail"] = "\n" + p.T("alert.detail", lang.V{"detail": botkit.Esc(detail)})
		} else {
			values["detail"] = ""
		}
	case alert.KindFailed:
		values["why"] = why(p, a.Args["reason"])
		values["product"] = WhereName(p, a.Args["product"])
	case alert.KindLogin, alert.KindLoginFailed:
		loginValues(p, a, values)
	}
	return p.T("alert."+a.Kind, values) + "\n\n" + status(p, a, now)
}

// loginValues fills the sign-in event's words: who, how, and on failure why.
// The identity shown is the one the contract verified; a claimed account is
// marked as claimed, and an unknown person is said to be unknown.
func loginValues(p lang.Printer, a monitorv1.Alert, values lang.V) {
	values["method"] = p.T("login.method." + knownOr(a.Args["method"], loginMethods, "other"))
	values["reason"] = p.T("login.reason." + knownOr(a.Args["reason"], loginReasons, "other"))
	who := p.T("login.who.unknown")
	if id := a.Args["telegram_id"]; id != "" && id != "0" {
		key := "login.who.verified"
		if a.Args["claimed"] == "1" {
			key = "login.who.claimed"
		}
		who = p.T(key, lang.V{"id": values["telegram_id"]})
		if name := strings.TrimSpace(a.Args["name"]); name != "" {
			who += " — " + botkit.Esc(name)
		}
		if u := strings.TrimSpace(a.Args["username"]); u != "" {
			who += " (@" + botkit.Esc(strings.TrimPrefix(u, "@")) + ")"
		}
	}
	values["who"] = who
	if target := a.Args["target"]; target != "" {
		values["target"] = "\n" + p.T("login.target", lang.V{"target": botkit.Esc(target)})
	} else {
		values["target"] = ""
	}
	if _, ok := values["count"]; !ok {
		values["count"] = 1
	}
}

var loginMethods = map[string]bool{ //nolint:gochecknoglobals // never written
	monitorv1.LoginTelegram: true, monitorv1.LoginLink: true, monitorv1.LoginCreatorLink: true,
	monitorv1.LoginPassword: true, monitorv1.LoginPasswordEnroll: true, monitorv1.LoginEntry: true,
}

var loginReasons = map[string]bool{ //nolint:gochecknoglobals // never written
	monitorv1.LoginReasonUnverified: true, monitorv1.LoginReasonExpired: true,
	monitorv1.LoginReasonUsed: true, monitorv1.LoginReasonInvalidLink: true,
	monitorv1.LoginReasonBadPassword: true, monitorv1.LoginReasonUnavailable: true,
	monitorv1.LoginReasonRateLimited: true, monitorv1.LoginReasonWrongBot: true,
	monitorv1.LoginReasonBadRequest: true,
}

func knownOr(v string, known map[string]bool, other string) string {
	if known[v] {
		return v
	}
	return other
}

func status(p lang.Printer, a monitorv1.Alert, now time.Time) string {
	// A sign-in event is news, not a problem that gets fixed: its line is
	// when it happened, never "recovered".
	if a.Kind == alert.KindLogin || a.Kind == alert.KindLoginFailed {
		return p.T("status.reported", lang.V{"time": p.DateTime(a.OpenedAt)})
	}
	key, at := "status.open", a.OpenedAt
	switch {
	case !a.ResolvedAt.IsZero():
		outcome := a.Args["outcome"]
		if outcome == "" {
			outcome = alert.OutcomeRecovered
		}
		key, at = "status."+outcome, a.ResolvedAt
	case a.MutedUntil.After(now):
		key, at = "status.muted", a.MutedUntil
	case a.AckedBy != "":
		key = "status.acked"
	}
	return p.T(key, lang.V{"time": p.DateTime(at)})
}
