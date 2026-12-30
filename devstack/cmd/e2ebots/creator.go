package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const planUploader = "plan-uploader-dev"

func (r *runner) purchases(ctx context.Context, u int64) ([]creatorv1.Purchase, error) {
	l, err := natsx.Request[creatorv1.ForUser, creatorv1.PurchaseList](ctx, r.nc, creatorv1.SubjPurchases,
		creatorv1.ForUser{Caller: r.caller, User: fmt.Sprintf("user:%d", u)})
	return l.Items, err
}

func (r *runner) instances(ctx context.Context, u int64) ([]creatorv1.Instance, error) {
	l, err := natsx.Request[creatorv1.ForUser, creatorv1.InstanceList](ctx, r.nc, creatorv1.SubjInstances,
		creatorv1.ForUser{Caller: r.caller, User: fmt.Sprintf("user:%d", u)})
	return l.Items, err
}

// customerBot registers a fake Telegram bot a customer "made with BotFather".
func (r *runner) customerBot(n int64) (username, token string, err error) {
	id := 880_000_000 + (r.base%1_000_000)*10 + n
	username = fmt.Sprintf("e2e_cust_%d_bot", id)
	token = fmt.Sprintf("%d:AAe2eCustomerTokenxxxxxxxxxxxxxxxxxxx", id)
	return username, token, r.tg.register(username, token, false)
}

// toBuyScreen walks a customer to the "send me your bot's token" screen.
func (r *runner) toBuyScreen(u int64) error {
	t := r.tg
	if _, err := t.sayAnd(creatorBot, u, "/start", has("اجارهٔ ربات تلگرام")); err != nil {
		return err
	}
	if _, err := t.pressAnd(creatorBot, u, "فروشگاه", has("کدام ربات را می‌خواهید")); err != nil {
		return err
	}
	if _, err := t.pressAnd(creatorBot, u, "Uploader", has("Uploader dev", "قیمت: ۱ TON")); err != nil {
		return err
	}
	_, err := t.pressAnd(creatorBot, u, "خرید Uploader dev", has("@BotFather", "توکن"))
	return err
}

func userMsgDeleted(h []msg, text string) bool {
	for _, m := range h {
		if m.From == "user" && m.Text == text {
			return m.Deleted
		}
	}
	return false
}

func (r *runner) containers() (string, error) {
	out, err := exec.Command("docker", "ps", "--filter", "label=platform.managed=true", "--filter", "name=^inst-", "--format", "{{.Names}} {{.Status}}").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *runner) creatorScenarios(ctx context.Context) error {
	const sc = "creator"
	t := r.tg
	c0, c1, c2 := r.uid(10), r.uid(11), r.uid(12)
	if err := r.fund(ctx, c1, 5*oneTON); err != nil {
		return err
	}
	if err := r.fund(ctx, c2, 5*oneTON); err != nil {
		return err
	}
	_, tok1, err := r.customerBot(1)
	if err != nil {
		return err
	}

	if err := r.check(sc, "catalog lists the products and the plan", func() error {
		if _, err := t.sayAnd(creatorBot, c1, "/start", has("اجارهٔ ربات تلگرام")); err != nil {
			return err
		}
		if _, err := t.pressAnd(creatorBot, c1, "فروشگاه", has("کدام ربات را می‌خواهید")); err != nil {
			return err
		}
		h, err := t.pressAnd(creatorBot, c1, "Uploader", has("Uploader dev", "۱ TON", "۱ ماه"))
		if err != nil {
			return err
		}
		_ = h
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "insufficient funds: the wallet-bot link is offered, token deleted, nothing charged", func() error {
		if err := r.toBuyScreen(c0); err != nil {
			return err
		}
		_, tok0, err := r.customerBot(0)
		if err != nil {
			return err
		}
		h, err := t.sayAnd(creatorBot, c0, tok0, has("موجودی کافی نیست"))
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		if bt, ok := m.hasButton("شارژ کیف پول"); !ok || bt.URL != "https://t.me/"+walletBot+"?start=topup" {
			return fmt.Errorf("walletbot link: %+v", m.Keyboard)
		}
		// following the link: walletbot gets "/start topup" and must open the top-up screen
		if _, err := t.sayAnd(walletBot, c0, "/start topup", has("مبلغ شارژ را به TON")); err != nil {
			return fmt.Errorf("the deep link from creatorbot does not open the top-up screen: %w", err)
		}
		all, _ := t.history(creatorBot, c0)
		if !userMsgDeleted(all, tok0) {
			return fmt.Errorf("the token message is still in the chat")
		}
		if ps, _ := r.purchases(ctx, c0); len(ps) != 0 {
			return fmt.Errorf("a purchase was recorded: %+v", ps)
		}
		if got := r.bal(ctx, c0); got != 0 {
			return fmt.Errorf("charged: %s", ton(got))
		}
		return nil
	}); err != nil {
		return err
	}

	revBefore := r.revenue(ctx)
	if err := r.check(sc, "bad token: refused, deleted from the chat, nothing charged", func() error {
		if err := r.toBuyScreen(c1); err != nil {
			return err
		}
		h, err := t.sayAnd(creatorBot, c1, "123:not-a-token", has("شبیه توکن ربات نیست"))
		if err != nil {
			return err
		}
		all, _ := t.history(creatorBot, c1)
		if !userMsgDeleted(all, "123:not-a-token") {
			return fmt.Errorf("the token message is still in the chat")
		}
		_ = h
		// well formed, but Telegram says no (revoked)
		revoked := fmt.Sprintf("%d:AArevokedTokenxxxxxxxxxxxxxxxxxxxxxxxx", 870_000_000+r.base%1_000_000)
		if err := t.register("e2e_revoked_bot", revoked, true); err != nil {
			return err
		}
		if _, err := t.sayAnd(creatorBot, c1, revoked, has("توکن")); err != nil {
			return err
		}
		all, _ = t.history(creatorBot, c1)
		if !userMsgDeleted(all, revoked) {
			return fmt.Errorf("the revoked token message is still in the chat")
		}
		if ps, _ := r.purchases(ctx, c1); len(ps) != 0 {
			return fmt.Errorf("a purchase was recorded: %+v", ps)
		}
		return r.wantBal(ctx, c1, 5*oneTON)
	}); err != nil {
		return err
	}

	var inst creatorv1.Instance
	if err := r.check(sc, "buy: token deleted, saga runs, a real uploader container starts, status reaches done, money captured", func() error {
		before, _ := r.containers()
		if _, err := t.sayAnd(creatorBot, c1, tok1, has("تأیید خرید", "e2e_cust_")); err != nil {
			return err
		}
		all, _ := t.history(creatorBot, c1)
		if !userMsgDeleted(all, tok1) {
			return fmt.Errorf("the token message is still in the chat")
		}
		if _, err := t.pressAnd(creatorBot, c1, "بله، بخر", has("در حال ساخت")); err != nil {
			return err
		}
		end := time.Now().Add(150 * time.Second)
		for {
			time.Sleep(3 * time.Second)
			h, _ := t.history(creatorBot, c1)
			m, _ := lastBot(h)
			if strings.Contains(m.Plain(), "آماده است") {
				break
			}
			if bt, ok := m.hasButton("تازه‌سازی"); ok {
				_ = t.pressRaw(creatorBot, c1, 0, m.ID, bt.Data, false)
			} else if time.Now().After(end) || strings.Contains(m.Plain(), "نشد") {
				return fmt.Errorf("the status screen ended on:\n%s", transcript(creatorBot, c1, h))
			}
			if time.Now().After(end) {
				return fmt.Errorf("status never reached done:\n%s", transcript(creatorBot, c1, h))
			}
		}
		if err := r.wantBal(ctx, c1, 4*oneTON); err != nil {
			return err
		}
		if got := r.revenue(ctx) - revBefore; got != oneTON {
			return fmt.Errorf("revenue rose by %s, want 1 TON", ton(got))
		}
		ps, _ := r.purchases(ctx, c1)
		if len(ps) != 1 || ps[0].State != "completed" {
			return fmt.Errorf("purchases: %+v", ps)
		}
		is, err := r.instances(ctx, c1)
		if err != nil || len(is) != 1 {
			return fmt.Errorf("instances: %+v %v", is, err)
		}
		inst = is[0]
		if inst.Desired != "running" || inst.ExpiresAt.Before(time.Now().Add(29*24*time.Hour)) {
			return fmt.Errorf("instance: %+v", inst)
		}
		// agentd started a real container, which talks to faketg as the customer's bot
		name := "inst-" + "" // the local name is a hash of the id; find the new one instead
		_ = name
		after, _ := r.containers()
		if len(strings.Split(after, "\n")) != len(strings.Split(before, "\n"))+1 {
			return fmt.Errorf("containers before:\n%s\nafter:\n%s", before, after)
		}
		return r.containerTalksToFaketg(strings.Split(inst.Username, "\n")[0], 30*time.Second)
	}); err != nil {
		return err
	}

	if err := r.check(sc, "the same Telegram bot bought twice is refused bot_already_active, nothing charged", func() error {
		if err := r.toBuyScreen(c2); err != nil {
			return err
		}
		if _, err := t.sayAnd(creatorBot, c2, tok1, has("تأیید خرید")); err != nil {
			return err
		}
		if _, err := t.pressAnd(creatorBot, c2, "بله، بخر", has("دو بار اجاره نمی‌شود")); err != nil {
			return err
		}
		if err := r.wantBal(ctx, c2, 5*oneTON); err != nil {
			return err
		}
		is, _ := r.instances(ctx, c2)
		if len(is) != 0 {
			return fmt.Errorf("c2 got an instance of someone else's bot: %+v", is)
		}
		var n int
		if err := r.pg.QueryRow(ctx, `select count(*) from instances where username = $1 and desired <> 'removed'`, inst.Username).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("%d live instances of %s (%v)", n, inst.Username, err)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "renew: the term moves a full period, the price is charged once", func() error {
		if _, err := t.sayAnd(creatorBot, c1, "/start", has("اجارهٔ ربات تلگرام")); err != nil {
			return err
		}
		if _, err := t.pressAnd(creatorBot, c1, "ربات‌های من", has("ربات‌های من")); err != nil {
			return err
		}
		if _, err := t.pressAnd(creatorBot, c1, inst.Username, has("تمدید خودکار", "هزینهٔ تمدید")); err != nil {
			return err
		}
		if _, err := t.pressAnd(creatorBot, c1, "تمدید", has("بعد از تمدید")); err != nil {
			return err
		}
		revB, balB := r.revenue(ctx), r.bal(ctx, c1)
		if _, err := t.pressAnd(creatorBot, c1, "بله، تمدید کن", has("در حال تمدید")); err != nil {
			return err
		}
		end := time.Now().Add(120 * time.Second)
		for {
			time.Sleep(3 * time.Second)
			h, _ := t.history(creatorBot, c1)
			m, _ := lastBot(h)
			if strings.Contains(m.Plain(), "تمدید شد") {
				break
			}
			if bt, ok := m.hasButton("تازه‌سازی"); ok {
				_ = t.pressRaw(creatorBot, c1, 0, m.ID, bt.Data, false)
			}
			if time.Now().After(end) {
				return fmt.Errorf("renewal never finished:\n%s", transcript(creatorBot, c1, h))
			}
		}
		if err := r.wantBal(ctx, c1, balB-oneTON); err != nil {
			return err
		}
		if got := r.revenue(ctx) - revB; got != oneTON {
			return fmt.Errorf("revenue rose by %s, want 1 TON", ton(got))
		}
		is, err := r.instances(ctx, c1)
		if err != nil || len(is) != 1 {
			return fmt.Errorf("%+v %v", is, err)
		}
		if d := is[0].ExpiresAt.Sub(inst.ExpiresAt); d < 29*24*time.Hour || d > 31*24*time.Hour {
			return fmt.Errorf("the term moved by %v", d)
		}
		inst = is[0]
		return nil
	}); err != nil {
		return err
	}

	if err := r.check(sc, "another user's instance is invisible: the list, a stale button, a deep link", func() error {
		h, err := t.sayAnd(creatorBot, c2, "/start", has("اجارهٔ ربات تلگرام"))
		if err != nil {
			return err
		}
		_ = h
		h, err = t.pressAnd(creatorBot, c2, "ربات‌های من", has("هنوز رباتی ندارید"))
		if err != nil {
			return err
		}
		m, _ := lastBot(h)
		if strings.Contains(m.Plain(), inst.Username) {
			return fmt.Errorf("c2 sees c1's bot: %s", m.Plain())
		}
		// c1's own button, sent by c2 into c2's chat
		h1, _ := t.history(creatorBot, c1)
		var data string
		for _, x := range live(h1) {
			if b, ok := x.hasButton(inst.Username); ok {
				data = b.Data
			}
		}
		if data == "" {
			// the detail screen's buttons name the instance too: open it again
			if _, err := t.sayAnd(creatorBot, c1, "/start", has("اجارهٔ ربات تلگرام")); err != nil {
				return err
			}
			h1, err = t.pressAnd(creatorBot, c1, "ربات‌های من", has(inst.Username))
			if err != nil {
				return err
			}
			mm, _ := lastBot(h1)
			if b, ok := mm.hasButton(inst.Username); ok {
				data = b.Data
			}
		}
		if data == "" {
			return fmt.Errorf("could not find c1's instance button")
		}
		if _, err := t.act(creatorBot, c2, "c2 presses c1's instance button", func() error {
			return t.pressRaw(creatorBot, c2, 0, m.ID, data, true)
		}, func(h []msg) bool {
			x, ok := lastBot(h)
			return ok && !strings.Contains(x.Plain(), inst.Username) && strings.Contains(x.Plain(), "پیدا نشد")
		}); err != nil {
			return err
		}
		suffix := strings.TrimPrefix(inst.ID, "inst:")
		_, err = t.sayAnd(creatorBot, c2, "/start bot_"+suffix, func(h []msg) bool {
			x, ok := lastBot(h)
			return ok && !strings.Contains(x.Plain(), inst.Username)
		})
		return err
	}); err != nil {
		return err
	}

	return r.expiryNotices(ctx, c1, inst)
}

// expiryNotices shortens the term with direct database edits and lets
// creatord's own sweeper run (EXPIRY_NOTICE_INTERVAL=3s in the devstack).
func (r *runner) expiryNotices(ctx context.Context, u int64, inst creatorv1.Instance) error {
	const sc = "creator"
	t := r.tg
	type point struct {
		kind, expires, grace, text string
	}
	points := []point{
		{"d7", "now() + interval '6 days 23 hours'", "now() + interval '9 days 23 hours'", "۷ روز دیگر"},
		{"d3", "now() + interval '2 days 23 hours'", "now() + interval '5 days 23 hours'", "۳ روز دیگر"},
		{"d1", "now() + interval '10 hours'", "now() + interval '3 days 10 hours'", "کمتر از یک روز دیگر"},
		{"grace", "now() - interval '1 hour'", "now() + interval '2 days'", "در مهلت تمدید است"},
		{"stopped", "now() - interval '4 days'", "now() - interval '1 hour'", "متوقف شد"},
	}
	total := 0
	for _, p := range points {
		if err := r.check(sc, "expiry notice "+p.kind+": fires once", func() error {
			if _, err := r.pg.Exec(ctx, `update subscriptions set started_at = (`+p.expires+`) - interval '30 days', expires_at = `+p.expires+`, grace_until = `+p.grace+`
				where id = (select subscription_id from instances where id = $1)`, inst.ID); err != nil {
				return fmt.Errorf("shorten the term: %w", err)
			}
			total++
			h, err := t.await(creatorBot, u, "the "+p.kind+" notice", func(h []msg) bool { return count(h, inst.Username, p.text) >= 1 })
			if err != nil {
				return err
			}
			_ = h
			time.Sleep(9 * time.Second) // three more sweeps: still once
			h, _ = t.history(creatorBot, u)
			if c := count(h, inst.Username, p.text); c != 1 {
				return fmt.Errorf("%d notices with %q, want exactly 1\n%s", c, p.text, transcript(creatorBot, u, h))
			}
			var kinds string
			if err := r.pg.QueryRow(ctx, `select coalesce(string_agg(kind, ',' order by kind), '') from instance_notices where instance_id = $1 and sent_at is not null and kind = $2`, inst.ID, p.kind).Scan(&kinds); err != nil || kinds != p.kind {
				return fmt.Errorf("instance_notices has %q for %s (%v)", kinds, p.kind, err)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// containerTalksToFaketg waits for the product container of the bot to have
// identified itself to faketg (its log line "telegram" names the bot).
func (r *runner) containerTalksToFaketg(username string, wait time.Duration) error {
	end := time.Now().Add(wait)
	for {
		ids, _ := exec.Command("docker", "ps", "-q", "--filter", "label=platform.managed=true", "--filter", "name=^inst-").Output()
		for _, id := range strings.Fields(string(ids)) {
			logs, _ := exec.Command("docker", "logs", id).CombinedOutput()
			if strings.Contains(string(logs), `"bot":"`+username+`"`) && strings.Contains(string(logs), "http://faketg:8080") {
				return nil
			}
		}
		if time.Now().After(end) {
			return fmt.Errorf("no product container reported bot %s against faketg", username)
		}
		time.Sleep(time.Second)
	}
}
