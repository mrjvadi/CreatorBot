package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

func (r *runner) campaigns(ctx context.Context, u int64) ([]adsv1.Campaign, error) {
	l, err := natsx.Request[adsv1.ForUser, adsv1.CampaignList](ctx, r.nc, adsv1.SubjMyCampaigns,
		adsv1.ForUser{Caller: r.adscall, User: fmt.Sprintf("user:%d", u)})
	return l.Items, err
}

func (r *runner) campaign(ctx context.Context, u int64, id int64) (adsv1.Campaign, error) {
	cs, err := r.campaigns(ctx, u)
	if err != nil {
		return adsv1.Campaign{}, err
	}
	for _, c := range cs {
		if c.ID == id {
			return c, nil
		}
	}
	return adsv1.Campaign{}, fmt.Errorf("campaign %d not found among %d", id, len(cs))
}

// newCampaign walks the advertiser through the bot and returns the campaign.
func (r *runner) newCampaign(ctx context.Context, u int64, channel, price string) (adsv1.Campaign, error) {
	t := r.tg
	if _, err := t.sayAnd(adsBot, u, "/start", has("تبلیغات")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.pressAnd(adsBot, u, "کمپین جدید", has("کدام کانال عضو بگیرد")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.sayAnd(adsBot, u, "@"+channel, has("کانال پیدا شد")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.pressAnd(adsBot, u, "همین باشد", has("لینک عضویت کانال")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.pressAnd(adsBot, u, "همین لینک", has("قیمت")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.sayAnd(adsBot, u, price, has("خلاصه")); err != nil {
		return adsv1.Campaign{}, err
	}
	if _, err := t.pressAnd(adsBot, u, "ثبت برای بررسی", func(h []msg) bool { return true }); err != nil {
		return adsv1.Campaign{}, err
	}
	var c adsv1.Campaign
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		cs, err := r.campaigns(ctx, u)
		if err != nil {
			return c, err
		}
		for _, x := range cs {
			if x.Title != "" && strings.Contains(x.JoinURL, channel) {
				return x, nil
			}
		}
		if time.Now().After(end) {
			h, _ := t.history(adsBot, u)
			return c, fmt.Errorf("no campaign for %s was created\n%s", channel, transcript(adsBot, u, h))
		}
	}
}

var refundRe = regexp.MustCompile(`([۰-۹٫٬]+) TON به کیف پول شما برمیگردد`)

func (r *runner) adsScenarios(ctx context.Context) error {
	const sc = "ads"
	t := r.tg
	d := r.uid(20)
	if err := r.fund(ctx, d, 5*oneTON); err != nil {
		return err
	}
	ch := fmt.Sprintf("e2eadchan%d", r.base%1_000_000)
	ch2 := "zz" + ch
	var cm adsv1.Campaign

	if err := r.check(sc, "new campaign: an unknown channel is refused; a real one is created pending", func() error {
		if _, err := t.sayAnd(adsBot, d, "/start", has("تبلیغات")); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "کمپین جدید", has("کدام کانال عضو بگیرد")); err != nil {
			return err
		}
		if _, err := t.sayAnd(adsBot, d, "@nochan_missing", func(h []msg) bool {
			m, ok := lastBot(h)
			return ok && strings.Contains(m.Plain(), "کانالی با این آدرس پیدا نشد")
		}); err != nil {
			return err
		}
		if cs, _ := r.campaigns(ctx, d); len(cs) != 0 {
			return fmt.Errorf("a campaign exists for an unknown channel")
		}
		if _, err := t.pressAnd(adsBot, d, "انصراف", has("لغو شد")); err != nil {
			return err
		}
		var err error
		if cm, err = r.newCampaign(ctx, d, ch, "0.01"); err != nil {
			return err
		}
		if cm.State != adsv1.StatePending || cm.PricePer100.Minor != oneTON/100 || cm.Advertiser != fmt.Sprintf("user:%d", d) {
			return fmt.Errorf("campaign: %+v", cm)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "operator approves in the panel; adsd tells the advertiser", func() error {
		if err := r.panel.do("POST", fmt.Sprintf("/api/admin/ads/campaigns/%d/decide", cm.ID), map[string]any{"approve": true}, nil); err != nil {
			return fmt.Errorf("operator decision: %w", err)
		}
		c, err := r.campaign(ctx, d, cm.ID)
		// approved with no budget yet: nothing to run on, "exhausted" until funded
		if err != nil || (c.State != adsv1.StateActive && c.State != adsv1.StateExhausted) {
			return fmt.Errorf("state %s (%v)", c.State, err)
		}
		// the notice comes from adsd with adsbot's token
		_, err = t.await(adsBot, d, "the approval notice", anyHas("تأیید شد", cm.Title))
		return err
	}); err != nil {
		return err
	}

	if err := r.check(sc, "a second campaign the operator rejects: the advertiser is told why", func() error {
		c2, err := r.newCampaign(ctx, d, ch2, "0.02")
		if err != nil {
			return err
		}
		if err := r.panel.do("POST", fmt.Sprintf("/api/admin/ads/campaigns/%d/decide", c2.ID), map[string]any{"approve": false, "note": "کانال مناسب نیست"}, nil); err != nil {
			return err
		}
		c, err := r.campaign(ctx, d, c2.ID)
		if err != nil || c.State != adsv1.StateRejected {
			return fmt.Errorf("state %s (%v)", c.State, err)
		}
		_, err = t.await(adsBot, d, "the rejection notice", anyHas("رد شد", "کانال مناسب نیست"))
		return err
	}); err != nil {
		return err
	}

	openCampaign := func() ([]msg, error) {
		if _, err := t.sayAnd(adsBot, d, "/start", has("تبلیغات")); err != nil {
			return nil, err
		}
		if _, err := t.pressAnd(adsBot, d, "کمپین‌های من", func(h []msg) bool { return true }); err != nil {
			return nil, err
		}
		return t.pressAnd(adsBot, d, cm.Title, has(cm.Title))
	}

	if err := r.check(sc, "fund: the wallet pays, the budget shows it", func() error {
		if _, err := openCampaign(); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "شارژ", func(h []msg) bool { return true }); err != nil {
			return err
		}
		if _, err := t.sayAnd(adsBot, d, "1", has("تأیید شارژ")); err != nil {
			return err
		}
		before := r.bal(ctx, d)
		if _, err := t.pressAnd(adsBot, d, "بله، شارژ کن", func(h []msg) bool { return true }); err != nil {
			return err
		}
		if err := r.wantBal(ctx, d, before-oneTON); err != nil {
			return err
		}
		c, err := r.campaign(ctx, d, cm.ID)
		if err != nil || c.Budget.Minor != oneTON || c.State != adsv1.StateActive {
			return fmt.Errorf("budget %+v state %s (%v)", c.Budget, c.State, err)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "pause then resume", func() error {
		if _, err := openCampaign(); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "توقف", has("متوقف شود")); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "بله، متوقف کن", func(h []msg) bool { return true }); err != nil {
			return err
		}
		if c, _ := r.campaign(ctx, d, cm.ID); c.State != adsv1.StatePaused {
			return fmt.Errorf("state %s, want paused", c.State)
		}
		if _, err := openCampaign(); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "ادامه", has("ادامه پیدا کند")); err != nil {
			return err
		}
		if _, err := t.pressAnd(adsBot, d, "بله، ادامه بده", func(h []msg) bool { return true }); err != nil {
			return err
		}
		if c, _ := r.campaign(ctx, d, cm.ID); c.State != adsv1.StateActive {
			return fmt.Errorf("state %s, want active", c.State)
		}
		return nil
	}); err != nil {
		return err
	}

	return r.check(sc, "delete: the refund the screen promised is the refund the wallet pays", func() error {
		if _, err := openCampaign(); err != nil {
			return err
		}
		h, err := t.pressAnd(adsBot, d, "حذف", has("به کیف پول شما برمی‌گردد"))
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		g := refundRe.FindStringSubmatch(m.Plain())
		if g == nil {
			return fmt.Errorf("no refund on the screen: %s", m.Plain())
		}
		before := r.bal(ctx, d)
		if _, err := t.pressAnd(adsBot, d, "بله، حذف کن", has("کمپین حذف شد")); err != nil {
			return err
		}
		var want int64
		want = parseTON(g[1])
		if err := r.wantBal(ctx, d, before+want); err != nil {
			return fmt.Errorf("screen promised %s: %w", g[1], err)
		}
		if want != oneTON {
			return fmt.Errorf("refund %s, want the whole 1 TON (nothing was spent)", ton(want))
		}
		// a deleted campaign is gone from the advertiser's list, and the
		// escrow gave back everything (the ledger balance above)
		if c, err := r.campaign(ctx, d, cm.ID); err == nil {
			return fmt.Errorf("the deleted campaign is still listed: %+v", c)
		}
		return nil
	})
}

// parseTON reads "1.25" as nanoton without a float.
func parseTON(s string) int64 {
	s = strings.NewReplacer("۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9", "٫", ".", "٬", "").Replace(s)
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "000000000")[:9]
	var w, f int64
	fmt.Sscan(whole, &w)
	for _, c := range frac {
		f = f*10 + int64(c-'0')
	}
	return w*oneTON + f
}
