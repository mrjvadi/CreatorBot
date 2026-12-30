package groupbot_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/monitor/internal/switches"
)

func (r *rig) last() said { return r.chat.sent[len(r.chat.sent)-1] }

func TestTheTestButtonShowsOneLinePerStep(t *testing.T) {
	r := newRig(t)
	r.press(helper, group, "t:inst:a")
	got := r.last().text
	for _, want := range []string{"✅ Program", "❌ Telegram: Telegram rejects its token", "❔ newer: new_code"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q: %q", want, got)
		}
	}
	if !reflect.DeepEqual(r.dir.checked, []string{"inst:a"}) {
		t.Fatalf("checked %v", r.dir.checked)
	}
	r.dir.refuse = errorsv1.New(errorsv1.CodeFailedPrecondition, "x").WithReason("too_soon")
	r.press(helper, group, "t:inst:a")
	if got := r.last().text; !strings.Contains(got, "less than a minute") {
		t.Errorf("%q", got)
	}
}

func TestRestartIsAskedFirstConfirmedByTheAskerAndRecorded(t *testing.T) {
	r := newRig(t)
	r.press(helper, group, "w:inst:a")
	if len(r.dir.restarts) != 0 {
		t.Fatal("restarted without being confirmed")
	}
	r.press(owner, group, "yw:inst:a:11") // somebody else's confirmation
	r.press(stranger, group, "yw:inst:a:66")
	if len(r.dir.restarts) != 0 {
		t.Fatalf("restarts = %v", r.dir.restarts)
	}
	r.press(helper, group, "yw:inst:a:11")
	if !reflect.DeepEqual(r.dir.restarts, []string{"inst:a tg:11"}) {
		t.Fatalf("restarts = %v", r.dir.restarts)
	}
	actions, err := r.store.Actions(context.Background(), 1, 0)
	r.must(err)
	if actions[0].UserID != helper || actions[0].Action != "button yw" || !strings.HasPrefix(actions[0].Target, "inst:a") || actions[0].Result != "ok" {
		t.Fatalf("%+v", actions)
	}
}

func TestASwitchedOffButtonDoesNothing(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.must(r.store.SetSwitch(ctx, switches.Test, false))
	r.must(r.store.SetSwitch(ctx, switches.Restart, false))
	r.press(helper, group, "t:inst:a")
	r.press(helper, group, "yw:inst:a:11")
	if len(r.dir.checked)+len(r.dir.restarts) != 0 {
		t.Fatalf("%v %v", r.dir.checked, r.dir.restarts)
	}
}
