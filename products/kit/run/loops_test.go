package run

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitReturnsOnceEveryLoopHasReturned(t *testing.T) {
	var l Loops
	var n atomic.Int32
	for i := 0; i < 3; i++ {
		l.Go(func() { time.Sleep(20 * time.Millisecond); n.Add(1) })
	}
	if !l.Wait(2*time.Second) || n.Load() != 3 {
		t.Fatalf("waited for %d of 3 loops", n.Load())
	}
}

func TestWaitGivesUpAtTheGracePeriod(t *testing.T) {
	var l Loops
	release := make(chan struct{})
	defer close(release)
	l.Go(func() { <-release })
	if l.Wait(30 * time.Millisecond) {
		t.Fatal("a stuck loop must not hold the process past its grace")
	}
}

func TestEveryRunsAtOnceThenOnATickAndStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	done := make(chan struct{})
	go func() {
		Every(ctx, 10*time.Millisecond, func(context.Context) { n.Add(1) })
		close(done)
	}()
	deadline := time.After(2 * time.Second)
	for n.Load() < 3 {
		select {
		case <-deadline:
			t.Fatal("did not tick")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-deadline:
		t.Fatal("did not stop with its context")
	}
}

func TestEveryAfterDoesNotCallAtOnceButKeepsCalling(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	done := make(chan struct{})
	go func() { EveryAfter(ctx, 20*time.Millisecond, func(context.Context) { n.Add(1) }); close(done) }()
	time.Sleep(5 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("called before the first interval")
	}
	time.Sleep(70 * time.Millisecond)
	cancel()
	<-done
	if n.Load() < 2 {
		t.Fatalf("called %d times", n.Load())
	}
}
