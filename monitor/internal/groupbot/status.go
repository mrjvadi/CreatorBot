package groupbot

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/deliver"
	"github.com/mrjvadi/monitor/internal/store"
)

const (
	maxAlerts = 8
	maxErrors = 8
)

func (b *Bot) status(ctx context.Context, r request) error {
	servers, err := b.Store.Servers(ctx)
	if err != nil {
		return err
	}
	components, err := b.Store.Components(ctx)
	if err != nil {
		return err
	}
	open, err := b.Store.OpenAlerts(ctx)
	if err != nil {
		return err
	}
	lines := []string{b.Lang.T("st.head")}
	for _, s := range servers {
		lines = append(lines, b.server(s))
	}
	lines = append(lines, b.health(components)...)
	lines = append(lines, "", b.Lang.T("st.alerts", lang.V{"count": len(open)}))
	kb := botkit.NewKb()
	for _, a := range b.named(ctx, open[:min(len(open), maxAlerts)]...) {
		lines = append(lines, b.alertLine(a))
		kb.Row(botkit.Btn(b.Lang.T("btn.details")+" · "+alertName(a.Alert), "d:"+strconv.FormatInt(a.ID, 10)))
	}
	return b.say(ctx, r.msg, strings.Join(lines, "\n"), kb)
}

func (b *Bot) server(s monitorv1.Server) string {
	if b.Now().Sub(s.LastHeartbeat) > alert.SilentAfter {
		return b.Lang.T("st.silent", lang.V{"server": botkit.Esc(s.Server), "time": b.since(s.LastHeartbeat)})
	}
	return b.Lang.T("st.server", lang.V{
		"server": botkit.Esc(s.Server), "time": b.since(s.LastHeartbeat),
		"disk": int(s.Disk.FreeMB >> 10), "memory": int(s.MemAvailableMB),
	})
}

// health is the services that are down and how many bots run.
func (b *Bot) health(components []monitorv1.Component) []string {
	var down []string
	running, total := 0, 0
	for _, c := range components {
		switch {
		case c.Kind == alert.ComponentBot:
			total++
			if c.State == alert.StateRunning {
				running++
			}
		case c.State != alert.StateRunning && !slices.Contains(down, botkit.Esc(c.Name)):
			down = append(down, botkit.Esc(c.Name))
		}
	}
	services := b.Lang.T("st.services")
	if len(down) > 0 {
		services = b.Lang.T("st.down", lang.V{"names": strings.Join(down, ", ")})
	}
	return []string{services, b.Lang.T("st.bots", lang.V{"running": running, "total": total})}
}

func alertName(a monitorv1.Alert) string {
	for _, k := range []string{"name", "server", "source"} {
		if v := a.Args[k]; v != "" {
			return v
		}
	}
	return a.Kind
}

func (b *Bot) alertLine(a store.Alert) string {
	head, _, _ := strings.Cut(deliver.Render(b.Lang, a.Alert, b.Now()), "\n")
	return b.Lang.T("st.alert", lang.V{"title": head, "name": botkit.Esc(alertName(a.Alert))})
}

func (b *Bot) errorList(ctx context.Context, r request) error {
	list, err := b.Store.Errors(ctx, monitorv1.ErrorsOpen, "", maxErrors, 0)
	if err != nil {
		return err
	}
	if list.Total == 0 {
		return b.say(ctx, r.msg, b.Lang.T("errors.none"), nil)
	}
	lines := []string{b.Lang.T("errors.head", lang.V{"count": list.Total}), ""}
	kb := botkit.NewKb()
	for i, g := range list.Items {
		lines = append(lines, b.Lang.T("errors.line", lang.V{
			"id": int(g.ID), "source": deliver.WhereName(b.Lang, g.Source), "why": b.why(g), "count": int(g.Count), "time": b.since(g.LastAt),
		}))
		btn := botkit.Btn(b.Lang.T("btn.error", lang.V{"id": int(g.ID)}), "e:"+strconv.FormatInt(g.ID, 10))
		if i%2 == 0 {
			kb.Row(btn)
		} else {
			m := kb.Markup()
			m.InlineKeyboard[len(m.InlineKeyboard)-1] = append(m.InlineKeyboard[len(m.InlineKeyboard)-1], btn)
		}
	}
	return b.say(ctx, r.msg, strings.Join(lines, "\n"), kb)
}

// errorDetail is one group as the chat may see it: the scrubbed line, no
// stack.
func (b *Bot) errorDetail(ctx context.Context, id int64) (string, error) {
	d, err := b.Store.Error(ctx, id)
	if err != nil {
		return "", err
	}
	return b.Lang.T("error.detail", lang.V{
		"id": int(d.ID), "source": deliver.WhereName(b.Lang, d.Source), "why": b.why(d.ErrorGroup),
		"message": botkit.Esc(deliver.Scrub(d.Message)), "detail": botkit.Esc(deliver.Scrub(d.Error)), "count": int(d.Count),
		"first": b.Lang.DateTime(d.FirstAt), "last": b.Lang.DateTime(d.LastAt),
		"versions": botkit.Esc(strings.Join(d.Versions, ", ")), "bots": d.Bots,
	}), nil
}

// componentDetail is a service or bot an alert speaks of.
func (b *Bot) componentDetail(ctx context.Context, a store.Alert) (string, error) {
	id := a.Key[strings.IndexByte(a.Key, ':')+1:]
	if a.Kind == alert.KindService {
		id = "svc:" + id
	}
	c, err := b.Store.Component(ctx, id)
	if err != nil && a.Kind == alert.KindService {
		c, err = b.Store.Component(ctx, "http:"+a.Args["name"])
	}
	if err != nil {
		return deliver.Render(b.Lang, b.named(ctx, a)[0].Alert, b.Now()), nil //nolint:nilerr // nothing more is known than the alert says
	}
	var errs []monitorv1.ErrorGroup
	if c.Kind == alert.ComponentBot {
		errs, err = b.Store.ComponentErrors(ctx, c.ID, maxErrors)
	} else {
		var list monitorv1.ErrorList
		list, err = b.Store.Errors(ctx, monitorv1.ErrorsOpen, c.Name, maxErrors, 0)
		errs = list.Items
	}
	if err != nil {
		return "", err
	}
	name, who := c.Name, ""
	if c.Kind == alert.ComponentBot {
		n := b.Directory.Names(ctx, []string{c.Name})[c.Name]
		name, who = n.Title(c.Name), deliver.Who(b.Lang, c.Name, n)
	}
	lines := []string{b.Lang.T("component.detail", lang.V{
		"who": who, "name": botkit.Esc(name), "state": botkit.Esc(c.State), "time": b.since(c.Since), "count": len(errs),
	})}
	for _, g := range errs {
		lines = append(lines, b.Lang.T("errors.line", lang.V{
			"id": int(g.ID), "source": deliver.WhereName(b.Lang, g.Source), "why": b.why(g), "count": int(g.Count), "time": b.since(g.LastAt),
		}))
	}
	return strings.Join(lines, "\n"), nil
}
