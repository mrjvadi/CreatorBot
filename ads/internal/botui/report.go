package botui

import (
	"slices"
	"strconv"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// A campaign's report, in figures: the advertiser's own, or the read-only copy
// someone shared. No person is ever in it.

func (u *UI) report(c *botkit.Ctx) error {
	r, err := u.ads.CampaignReport(c.Context(), party(c.UserID), id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	return show(c, reportPage(r), botkit.NewKb().Screen("back_menu").Row(botkit.Back("c:"+c.Data), btnMenu()))
}

func (u *UI) sharedReport(c *botkit.Ctx, id string) error {
	_ = c.ClearFlow()
	r, err := u.ads.SharedReport(c.Context(), id)
	if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
		return show(c, errPage(t("ads.report.missing"), t("ads.report.missingBody")), botkit.NewKb().Screen("home").Row(btnMenu()))
	}
	if err != nil {
		return u.fail(c, err)
	}
	return show(c, reportPage(r), botkit.NewKb().Screen("home").Row(btnMenu()))
}

func reportPage(r adsv1.Report) *page.Page {
	state := t("ads.report.state." + r.State)
	if r.EndReason != "" {
		state = t("ads.report.withReason", v{"state": state, "reason": t("ads.report.end." + r.EndReason)})
	}
	p := page.New("📊", t("ads.report.title", v{"name": r.Label}))
	p.Card(reportRows(r, state)...)
	p.Table([]string{t("ads.report.what"), t("ads.report.count")}, reportFigures(r)...)
	if g := r.Outage; g != nil {
		p.Warn(t("ads.report.outage", v{"until": fa.DateTime(g.ValidUntil)}))
	}
	return p
}

func reportRows(r adsv1.Report, state string) []page.Row {
	rows := []page.Row{page.Strong(t("ads.report.status"), state)}
	if r.Run > 1 {
		rows = append(rows, page.KV(t("ads.report.run"), strconv.Itoa(r.Run)))
	}
	at := func(key string, when *time.Time) {
		if when != nil {
			rows = append(rows, page.KV(t(key), fa.DateTime(*when)))
		}
	}
	if r.Times != nil {
		at("ads.report.start", &r.Times.StartedAt)
		at("ads.report.finish", r.Times.EndedAt)
	}
	return append(rows, page.Code(t("ads.report.code"), r.ID))
}

// reportFigures are the counted rows; a figure the service did not give is
// left out, never shown as zero.
func reportFigures(r adsv1.Report) [][]string {
	var rows [][]string
	num := func(key string, n *int) {
		if n != nil {
			rows = append(rows, []string{t(key), fa.Int(int64(*n))})
		}
	}
	num("ads.report.viewers", r.Viewers)
	num("ads.report.joined", r.Joined)
	num("ads.report.still", r.StillIn)
	num("ads.report.leftCh", r.Left)
	if rem := r.Remaining; rem != nil {
		num("ads.report.toMembers", rem.Members)
		num("ads.report.toViewers", rem.Viewers)
	}
	if slices.Contains(r.Unavailable, adsv1.ShowViewers) {
		rows = append(rows, []string{t("ads.report.viewers"), t("ads.report.noViewers")})
	}
	return rows
}
