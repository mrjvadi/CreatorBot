package broker

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/ops/catalog"
)

const (
	listed     = 8
	errorsShow = 5
	// What the monitor says of a component that needs no word.
	stateRunning, stateGone = "running", "gone"
)

// outside is a text somebody else wrote, on one line and short, so that it
// cannot pass for a line of the broker's own.
func outside(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.C, r) }), " ")
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

func (b *Broker) when(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(b.Zone).Format("2006-01-02 15:04")
}

func health(p lang.Printer, word string) string {
	switch word {
	case "healthy", "unhealthy", "stopped":
		return p.T("ops.health." + word)
	}
	return p.T("ops.health.unknown")
}

func ownerID(user string) string { return strings.TrimPrefix(user, "user:") }

func lines(l ...string) string { return strings.Join(l, "\n") }

func (b *Broker) read(ctx context.Context, p lang.Printer, owner int64, a catalog.Action) (string, error) {
	switch a.Name {
	case nilopsv1.ActionStatus:
		return b.status(ctx, p)
	case nilopsv1.ActionErrors:
		return b.errorList(ctx, p)
	case nilopsv1.ActionToday:
		return b.today(ctx, p)
	case nilopsv1.ActionLatest:
		return b.bots(ctx, p, owner, "")
	case nilopsv1.ActionBots:
		return b.bots(ctx, p, owner, a.Args[nilopsv1.ArgProduct])
	case nilopsv1.ActionUser:
		id, _ := strconv.ParseInt(a.Args[nilopsv1.ArgUser], 10, 64) // checked by the catalogue
		return b.user(ctx, p, id)
	}
	bot, err := b.Platform.Find(ctx, a.Args[nilopsv1.ArgBot])
	if err != nil {
		return "", err
	}
	return b.bot(p, a.Args[nilopsv1.ArgBot], bot), nil
}

func (b *Broker) status(ctx context.Context, p lang.Printer) (string, error) {
	st, err := b.Platform.Stats(ctx)
	if err != nil {
		return "", err
	}
	out := []string{p.T("ops.status.title"), p.T("ops.status.bots", lang.V{"all": st.Instances, "running": st.Running, "bad": st.Unhealthy})}
	o, err := b.Platform.Overview(ctx)
	if err != nil {
		// The monitor being silent is itself something to say.
		return lines(append(out, p.T("ops.unavailable"))...), nil //nolint:nilerr // the bots' figures are still told
	}
	return lines(append(out, overview(p, o)...)...), nil
}

func overview(p lang.Printer, o monitorv1.Overview) []string {
	silent, services, bad := 0, 0, []string{}
	for _, s := range o.Servers {
		if s.Silent {
			silent++
		}
	}
	for _, c := range o.Components {
		// Customers' bots are counted above; here are the platform's own.
		if c.Kind == "bot" || c.State == stateGone {
			continue
		}
		services++
		if c.State != stateRunning && len(bad) < listed {
			bad = append(bad, outside(c.Name, 40)+": "+outside(c.State, 20))
		}
	}
	out := []string{p.T("ops.status.servers", lang.V{"all": len(o.Servers), "silent": silent})}
	if len(bad) == 0 {
		out = append(out, p.T("ops.status.services", lang.V{"count": services}))
	} else {
		out = append(append(out, p.T("ops.status.problems")), bad...)
	}
	return append(out, p.T("ops.status.open", lang.V{"alerts": o.OpenAlerts, "errors": o.OpenErrors}))
}

func (b *Broker) errorList(ctx context.Context, p lang.Printer) (string, error) {
	list, err := b.Platform.Errors(ctx, errorsShow)
	if err != nil {
		return "", err
	}
	if len(list.Items) == 0 {
		return p.T("ops.errors.none"), nil
	}
	out := []string{p.T("ops.errors.title")}
	for _, e := range list.Items[:min(len(list.Items), errorsShow)] {
		out = append(out, p.T("ops.errors.line", lang.V{"source": outside(e.Source, 40), "message": outside(e.Message, 120),
			"count": e.Count, "at": b.when(e.LastAt)}))
	}
	return lines(out...), nil
}

func (b *Broker) today(ctx context.Context, p lang.Printer) (string, error) {
	rep, err := b.Platform.Report(ctx)
	if err != nil {
		return "", err
	}
	st, err := b.Platform.Stats(ctx)
	if err != nil {
		return "", err
	}
	var day creatorv1.ReportDay
	if len(rep.Daily) > 0 {
		day = rep.Daily[len(rep.Daily)-1]
	}
	income, err := moneyv1.New(moneyv1.AssetTON, day.RevenueMinor)
	if err != nil {
		return "", err
	}
	amount, err := income.Format(moneyv1.NewRegistry())
	if err != nil {
		return "", err
	}
	return lines(p.T("ops.today.title"),
		p.T("ops.today.people", lang.V{"new": day.NewUsers, "all": st.Users}),
		p.T("ops.today.bots", lang.V{"new": day.NewBots, "running": st.Running}),
		p.T("ops.today.sales", lang.V{"all": day.Purchases, "paid": day.PaidPurchases}),
		p.T("ops.today.income", lang.V{"amount": amount}),
		p.T("ops.today.pending", lang.V{"count": st.PendingTopups})), nil
}

func (b *Broker) user(ctx context.Context, p lang.Printer, id int64) (string, error) {
	u, err := b.Platform.User(ctx, id)
	if err != nil {
		return "", err
	}
	bots := u.Instances.Items
	out := []string{p.T("ops.user.title", lang.V{"id": strconv.FormatInt(id, 10)}),
		p.T("ops.user.seen", lang.V{"first": b.when(u.FirstActivity), "last": b.when(u.LastActivity)}),
		p.T("ops.user.bots", lang.V{"count": len(bots)})}
	for _, i := range bots[:min(len(bots), listed)] {
		out = append(out, p.T("ops.user.line", lang.V{"bot": outside(i.Username, 32), "product": outside(i.Product, 30),
			"version": outside(i.Version, 20), "health": health(p, i.Health)}))
	}
	if len(bots) > listed {
		out = append(out, p.T("ops.user.more", lang.V{"count": len(bots) - listed}))
	}
	return lines(out...), nil
}

func (b *Broker) bot(p lang.Printer, username string, i creatorv1.Instance) string {
	out := []string{p.T("ops.bot.title", lang.V{"bot": username})}
	if title := outside(i.Title, 60); title != "" {
		out = append(out, p.T("ops.bot.name", lang.V{"title": title}))
	}
	out = append(out,
		p.T("ops.bot.kind", lang.V{"product": outside(i.ProductTitle, 40), "version": outside(i.Version, 20)}),
		p.T("ops.bot.health", lang.V{"health": health(p, i.Health)}),
		p.T("ops.bot.owner", lang.V{"owner": ownerID(i.User)}))
	if !i.ExpiresAt.IsZero() {
		out = append(out, p.T("ops.bot.expires", lang.V{"at": b.when(i.ExpiresAt)}))
	}
	return lines(out...)
}

// restartQuestion is made from creator's record of the bot and the checked
// username, never from anything the model or the agent wrote.
func restartQuestion(p lang.Printer, a catalog.Action, i creatorv1.Instance) string {
	return p.T("ops.restart.ask", lang.V{"bot": a.Args[nilopsv1.ArgBot], "product": outside(i.Product, 30),
		"version": outside(i.Version, 20), "owner": ownerID(i.User)})
}
