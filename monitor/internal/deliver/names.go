package deliver

import (
	"maps"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/creator"
)

// AboutBot is the instance an alert speaks of, or "".
func AboutBot(a monitorv1.Alert) string {
	name := a.Args["name"]
	if (a.Kind == alert.KindFailed || a.Kind == alert.KindRestart) && strings.HasPrefix(name, creator.InstancePrefix) {
		return name
	}
	return ""
}

// Name is the alert with its bot called by @username: "instance" keeps the id
// and "owner" says whose it is. Other alerts come back as they are.
func Name(a monitorv1.Alert, names map[string]creator.Named) monitorv1.Alert {
	id := AboutBot(a)
	if id == "" {
		return a
	}
	args := maps.Clone(a.Args)
	args["name"], args["instance"], args["owner"] = names[id].Title(id), id, names[id].Owner
	a.Args = args
	return a
}

// Who are the lines under a bot's title: its owner, and the instance id when
// the title is not already the id.
func Who(p lang.Printer, id string, n creator.Named) string {
	var out string
	if n.Owner != "" {
		out = "\n" + p.T("who.owner", lang.V{"owner": botkit.Esc(n.Owner)})
	}
	if n.Username != "" {
		out += "\n" + p.T("who.id", lang.V{"id": botkit.Esc(id)})
	}
	return out
}

// Head is one bot: its title and who it is.
func Head(p lang.Printer, id string, n creator.Named) string {
	title := "<code>" + botkit.Esc(id) + "</code>"
	if n.Username != "" {
		title = "<b>" + botkit.Esc(n.Title(id)) + "</b>"
	}
	return title + Who(p, id, n)
}

// reasons are why the agent says a bot failed.
var reasons = map[string]bool{ //nolint:gochecknoglobals // never written
	"config_invalid": true, "unsupported": true, "crash_loop": true, "unhealthy": true, "dead": true,
	"paused": true, "reconfigure_failed": true, "unstable": true, "start_failed": true, "stop_failed": true,
	"image_not_present": true, "rollback_unhealthy": true, "previous_lost": true, "instance_gone": true, "killed": true,
}

// why is a failure's reason in words, with the word itself after it.
func why(p lang.Printer, code string) string {
	text := p.T("reason.other")
	exit, isExit := strings.CutPrefix(code, "exit_code_")
	n, err := strconv.Atoi(exit)
	switch {
	case code == "":
		return text
	case isExit && err == nil:
		text = p.T("reason.exit_code", lang.V{"code": n})
	case reasons[code]:
		text = p.T("reason." + code)
	}
	return text + " (<code>" + botkit.Esc(code) + "</code>)"
}
