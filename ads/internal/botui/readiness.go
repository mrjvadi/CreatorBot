package botui

import (
	"github.com/mrjvadi/platform-sdk-go/botkit"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"

	"github.com/mrjvadi/ads/internal/notify"
)

// needsMemberBot reports whether a campaign's page should carry the
// member-bot warning: it still wants to run, and its chat is not known to be
// covered. An empty readiness (an older service) shows nothing.
func needsMemberBot(cm adsv1.Campaign) bool {
	switch cm.State {
	case adsv1.StatePending, adsv1.StateActive, adsv1.StatePaused, adsv1.StateExhausted:
	default:
		return false
	}
	return cm.Readiness == adsv1.ReadinessUnchecked || cm.Readiness == adsv1.ReadinessNeeds
}

// page shows one campaign. While its chat is not covered the page carries the
// warning, the least-loaded bots as URL buttons and «بررسی دوباره»; known is
// the answer already in hand (after a recheck), else it is asked here. The
// advert's page never fails because the suggestions could not be had: it shows
// the warning without the list.
func (u *UI) page(c *botkit.Ctx, cm adsv1.Campaign, known *adsv1.Readiness) error {
	if !needsMemberBot(cm) {
		return show(c, campaignPage(cm), u.kbCampaign(cm))
	}
	r := adsv1.Readiness{ID: cm.ID, State: cm.Readiness}
	if known != nil {
		r = *known
	} else if got, err := u.ads.Readiness(c.Context(), party(c.UserID), cm.ID, false); err == nil {
		r = got
	}
	if r.State == adsv1.ReadinessCovered {
		cm.Readiness = adsv1.ReadinessCovered
		return show(c, campaignPage(cm), u.kbCampaign(cm))
	}
	p := campaignPage(cm)
	notify.AddReadiness(p, r)
	return show(c, p, u.kbCampaign(cm, notify.ReadinessRows(cm.ID, r)...))
}

// recheck is «بررسی دوباره»: ask again, skipping the cache, then show the page.
func (u *UI) recheck(c *botkit.Ctx) error {
	cm, err := u.find(c, id64(c.Data))
	if err != nil {
		return u.fail(c, err)
	}
	r, err := u.ads.Readiness(c.Context(), party(c.UserID), cm.ID, true)
	if err != nil {
		return u.fail(c, err)
	}
	if r.State == adsv1.ReadinessCovered {
		_ = c.Answer(t("ads.toast.covered"), false)
	} else {
		_ = c.Answer(t("ads.toast.notCovered"), false)
	}
	cm.Readiness = r.State
	return u.page(c, cm, &r)
}
