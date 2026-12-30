package deliver

import (
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/creator"
)

// numbers are the arguments written in the language's digits.
var numbers = map[string]bool{"count": true, "id": true, "free": true} //nolint:gochecknoglobals // never written

var stateWords = map[string]bool{"exited": true, "restarting": true, "down": true, "missing": true} //nolint:gochecknoglobals // never written

// Render is the message about an alert as it stands at now.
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
	if a.Kind == alert.KindFailed {
		values["why"] = why(p, a.Args["reason"])
	}
	return p.T("alert."+a.Kind, values) + "\n\n" + status(p, a, now)
}

func status(p lang.Printer, a monitorv1.Alert, now time.Time) string {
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
