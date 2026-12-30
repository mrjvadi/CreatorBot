package rollout_test

import (
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// A security rollout is forced: it ends an open fix rollout, which the
// catch-up reopens afterwards for the bots it still covers.

func (e *env) secure(id, label string) {
	e.t.Helper()
	e.publish(id, label, false, false)
	e.exec(`update product_versions set security = true where id = $1`, id)
	e.exec(`update product_versions set released = true, released_at = $2 where id = $1`, id, e.clk.Now())
}

func (e *env) items(rollout, state string) string {
	return e.scalar(`select coalesce(string_agg(instance_id, ',' order by instance_id), '')
	                   from rollout_items where rollout_id = $1 and state = $2`, rollout, state)
}

func TestASecurityRolloutEndsAnOpenFixAndTheFixComesBack(t *testing.T) {
	e := fixEnv(t)
	// Three bots of line 1.1 take the fix; the security release is for 1.0.
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_2", "srv_a")
	}
	e.add("inst:old", "ver_1", "srv_a")
	e.publish("ver_fix", "1.1.1", true, true)
	e.tick()
	fix, _ := e.fixRollout("ver_fix")
	if e.inFlight() != "inst:a" {
		t.Fatalf("in flight: %s", e.inFlight())
	}
	e.secure("ver_sec", "1.0.5")
	if _, err := e.startFleet("sec", "1.0.5", 1); err != nil {
		t.Fatal(err)
	}
	if _, st := e.fixRollout("ver_fix"); st != "stopped" {
		t.Fatalf("the fix is %s", st)
	}
	if got := e.items(fix, "skipped"); got != "inst:b,inst:c" {
		t.Fatalf("skipped: %s", got)
	}
	if got := e.items(fix, "upgrading"); got != "inst:a" {
		t.Fatalf("the bot being upgraded was interrupted: %s", got)
	}
	if r := e.scalar(`select reason from rollout_items where rollout_id = $1 and instance_id = 'inst:b'`, fix); r != creatorv1.ItemReasonSuperseded {
		t.Fatalf("reason %s", r)
	}
	if n := e.scalar(`select count(*) from version_admin_log where action = 'fix_superseded' and subject = $1`, fix); n != "1" {
		t.Fatalf("logged %s times", n)
	}
	// While the security rollout is open the fix starts nothing.
	e.tick()
	e.done()
	e.done()
	if e.version("inst:a") != "ver_fix" || e.version("inst:old") != "ver_sec" {
		t.Fatalf("a=%s old=%s", e.version("inst:a"), e.version("inst:old"))
	}
	for range 6 {
		e.tick()
		e.done()
	}
	if e.version("inst:b") != "ver_fix" || e.version("inst:c") != "ver_fix" {
		t.Fatalf("the catch-up did not return: b=%s c=%s", e.version("inst:b"), e.version("inst:c"))
	}
}

func TestAPausedFixEndedBySecurityComesBackPaused(t *testing.T) {
	e := fixEnv(t)
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_2", "srv_a")
	}
	e.add("inst:old", "ver_1", "srv_a")
	e.publish("ver_fix", "1.1.1", true, true)
	e.tick()
	e.fail("inst:a")
	fix, st := e.fixRollout("ver_fix")
	if st != "paused" {
		t.Fatalf("the fix is %s", st)
	}
	e.secure("ver_sec", "1.0.5")
	if _, err := e.startFleet("sec", "1.0.5", 1); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		e.tick()
		e.done()
	}
	if _, st = e.fixRollout("ver_fix"); st != "paused" || e.inFlight() != "" {
		t.Fatalf("after the security rollout: %s, in flight %q", st, e.inFlight())
	}
	if e.version("inst:old") != "ver_sec" || e.version("inst:b") != "ver_2" {
		t.Fatalf("old=%s b=%s", e.version("inst:old"), e.version("inst:b"))
	}
	if got := e.items(fix, "pending"); got != "inst:b,inst:c" {
		t.Fatalf("waiting for the operator: %s", got)
	}
}

func TestTheUpgradingBotFailingKeepsTheEndedFixPaused(t *testing.T) {
	e := fixEnv(t)
	for _, id := range []string{"inst:a", "inst:b"} {
		e.add(id, "ver_2", "srv_a")
	}
	e.add("inst:old", "ver_1", "srv_a")
	e.publish("ver_fix", "1.1.1", true, true)
	e.tick()
	e.secure("ver_sec", "1.0.5")
	if _, err := e.startFleet("sec", "1.0.5", 1); err != nil {
		t.Fatal(err)
	}
	e.fail("inst:a")
	for range 4 {
		e.tick()
		e.done()
	}
	if _, st := e.fixRollout("ver_fix"); st != "paused" || e.version("inst:b") != "ver_2" {
		t.Fatalf("the fix went on behind a failure: %s b=%s", st, e.version("inst:b"))
	}
}
