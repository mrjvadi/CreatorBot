package notify_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/notify"
)

// addPackage inserts a package of n bots expiring at T0. Each bot has the
// mirrored subscription a package bot has (see saga.startSubscription).
func (f *fixture) addPackage(id, user string, bots int) {
	f.t.Helper()
	f.exec(`insert into package_plans (id, title, price_minor, price_asset, term_days, grace_period_days, max_bots, ram_mb, cpu_millis)
	        values ('pp', 'بستهٔ <ویژه>', 2000000000, 'TON', 30, 3, 10, 256, 500) on conflict do nothing`)
	f.exec(`insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until)
	        values ($1, $2, 'pp', $3, $4, $5)`, id, user, T0.Add(-30*day), T0, T0.Add(3*day))
	f.exec(`insert into plans (id, product_id, version_id, title, free, price_minor, price_asset, term_days, renewable, grace_period_days)
	        values ('pl_pk', 'p', 'v', 'pkg bot', false, 2000000000, 'TON', 30, true, 3) on conflict do nothing`)
	for n := 0; n < bots; n++ {
		sub := fmt.Sprintf("sub_%s_%d", id, n)
		f.exec(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until, package_id)
		        values ($1, $2, 'pl_pk', 'v', $3, $4, $5, $6)`, sub, user, T0.Add(-30*day), T0, T0.Add(3*day), id)
		f.exec(`insert into instances (id, subscription_id, product_id, version_id, server_id, title, username, package_id)
		        values ($1, $2, 'p', 'v', 's', 'b', $3, $4)`, fmt.Sprintf("inst:%s_%d", id, n), sub, fmt.Sprintf("pb_%s_%d", id, n), id)
	}
}

func TestAPackageGetsOneNoticePerStageNotOnePerBot(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.addPackage("pkg_1", "user:42", 3)
	// An ordinary bot of the same customer still gets its own notice.
	r.f.add(withExpiry(basic))

	stages := []time.Time{T0.Add(-6*day - time.Hour), T0.Add(-2*day - time.Hour), T0.Add(-12 * time.Hour),
		T0.Add(time.Hour), T0.Add(3*day + time.Hour)}
	for i, at := range stages {
		r.at(at)
		r.sweep()
		r.sweep() // a second pass sends nothing more
		var pk, single int
		for _, m := range r.send.sent {
			if strings.Contains(m.text, "بسته") {
				pk++
			} else {
				single++
			}
		}
		if pk != i+1 || single != i+1 {
			t.Fatalf("stage %d: %d package notices, %d single-bot notices", i, pk, single)
		}
	}
	for _, m := range r.send.sent {
		if !strings.Contains(m.text, "بسته") {
			continue
		}
		if !strings.Contains(m.text, "بستهٔ &lt;ویژه&gt;") || !strings.Contains(m.text, "3 ربات") {
			t.Errorf("a package notice must name the package and its bots:\n%s", m.text)
		}
		if m.kb == nil || len(m.kb.InlineKeyboard) != 1 || len(m.kb.InlineKeyboard[0]) != 1 {
			t.Fatalf("want exactly one button: %+v", m.kb)
		}
		if u := m.kb.InlineKeyboard[0][0].URL; !strings.HasSuffix(u, "?start=packages") {
			t.Errorf("the button must lead to the packages screen, not a bot's page: %q", u)
		}
	}
	for n := 0; n < 3; n++ {
		if got := r.f.notices(fmt.Sprintf("inst:pkg_1_%d", n)); len(got) != 0 {
			t.Fatalf("a package bot got its own notice: %v", got)
		}
	}
}

func TestTwoSweepersSendAPackageNoticeOnce(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.addPackage("pkg_1", "user:42", 4)
	r.at(T0.Add(-12 * time.Hour))
	other := &fakeSender{}
	a, b := r.sweeper(notify.Config{}, r.send), r.sweeper(notify.Config{}, other)
	var wg sync.WaitGroup
	for _, sw := range []*notify.Sweeper{a, b, a, b} {
		wg.Add(1)
		go func(sw *notify.Sweeper) {
			defer wg.Done()
			if _, err := sw.Sweep(context.Background()); err != nil {
				t.Error(err)
			}
		}(sw)
	}
	wg.Wait()
	if n := r.send.count() + other.count(); n != 1 {
		t.Fatalf("%d notices for one package", n)
	}
}
