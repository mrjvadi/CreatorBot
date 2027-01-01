package groupbot

import (
	"strconv"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/alert"
)

// muteHours are the lengths a chat may silence an alert for.
var muteHours = []int{1, 8, 24} //nolint:gochecknoglobals // never written

// AlertButtons are the buttons under an alert's message; an ended alert has
// none. panelURL, when set, adds a link to the operator panel.
func AlertButtons(p lang.Printer, a monitorv1.Alert, panelURL string) *tg.InlineKeyboardMarkup {
	if !a.ResolvedAt.IsZero() || a.Kind == alert.KindLogin || a.Kind == alert.KindLoginFailed {
		return nil // sign-in news is reported, not acked or muted away
	}
	id := strconv.FormatInt(a.ID, 10)
	first := []tg.InlineKeyboardButton{botkit.Btn(p.T("btn.details"), "d:"+id)}
	if a.AckedBy == "" {
		first = append([]tg.InlineKeyboardButton{botkit.BtnPrimary(p.T("btn.seen"), "s:"+id)}, first...)
	}
	mutes := make([]tg.InlineKeyboardButton, 0, len(muteHours))
	for _, h := range muteHours {
		mutes = append(mutes, botkit.Btn(p.T("btn.mute", lang.V{"count": h}), "m:"+id+":"+strconv.Itoa(h)))
	}
	kb := botkit.NewKb().Row(first...).Row(mutes...)
	switch {
	case a.Kind == alert.KindError || a.Kind == alert.KindSpike:
		kb.Row(botkit.Btn(p.T("btn.resolve"), "r:"+id))
	case a.Kind == alert.KindService && (a.Args["state"] == "missing" || a.Args["state"] == "down"):
		kb.Row(botkit.Btn(p.T("btn.forget"), "f:"+a.Args["name"]))
	}
	if panelURL != "" {
		kb.Row(botkit.URLBtn(p.T("btn.panel"), panelURL))
	}
	return kb.Markup()
}
