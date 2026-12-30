package promoplan

import (
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

func TestSightingsOfShownButtonsAreSentOnceADay(t *testing.T) {
	r := newRig(t)
	r.prov.reads.Store(true)
	ad := btn(1, -100, 1)
	r.setPlan(1, ad)
	r.puller.Sync(t.Context())
	rep := NewReporter(r.puller, nil)
	lock := linkv1.PlanButton{ID: 1, URL: "https://t.me/my_own_lock"} // same number, not the ad
	rep.Saw(7, []linkv1.PlanButton{ad, lock})
	rep.Saw(7, []linkv1.PlanButton{ad})
	rep.Flush(t.Context())
	got := r.prov.batches()
	if len(got) != 1 || len(got[0].Items) != 1 || got[0].Items[0].User != 7 || got[0].Items[0].Button != 1 {
		t.Fatalf("%+v", got)
	}
	rep.Saw(7, []linkv1.PlanButton{ad})
	rep.Flush(t.Context())
	if len(r.prov.batches()) != 1 {
		t.Fatalf("told twice: %+v", r.prov.batches())
	}
	r.advance(helloEvery + time.Minute) // nothing to say: still says it reports
	rep.Flush(t.Context())
	if got := r.prov.batches(); len(got) != 2 || len(got[1].Items) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAnOlderPromoBotIsLeftAloneForAWhileAndItsButtonsStillShow(t *testing.T) {
	r := newRig(t)
	ad := btn(1, -100, 1)
	r.setPlan(1, ad)
	r.puller.Sync(t.Context())
	rep := NewReporter(r.puller, nil)
	rep.Saw(7, []linkv1.PlanButton{ad})
	rep.Flush(t.Context())
	r.prov.reads.Store(true) // updated, but it was only just asked
	rep.Saw(8, []linkv1.PlanButton{ad})
	rep.Flush(t.Context())
	if len(r.prov.batches()) != 0 {
		t.Fatalf("asked again at once: %+v", r.prov.batches())
	}
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 1 {
		t.Fatal(got)
	}
	r.advance(oldPeerFor + time.Minute)
	rep.Flush(t.Context())
	if got := r.prov.batches(); len(got) != 1 || len(got[0].Items) != 1 || got[0].Items[0].User != 8 {
		t.Fatalf("%+v", got)
	}
}

func TestSawNeverBlocks(t *testing.T) {
	r := newRig(t)
	ad := btn(1, -100, 1)
	r.setPlan(1, ad)
	r.puller.Sync(t.Context())
	rep := NewReporter(r.puller, nil)
	done := make(chan struct{})
	go func() {
		for i := range seenQueue * 2 {
			rep.Saw(int64(i+1), []linkv1.PlanButton{ad})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Saw waited for a full queue")
	}
}
