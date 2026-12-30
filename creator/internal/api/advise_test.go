package api

import (
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/placement"
)

func TestAdviseServer(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a := &API{now: func() time.Time { return now }, cfg: Config{MaxSilence: time.Minute}}
	known := placement.Server{ID: "s", Used: 0, LastSeen: now.Add(-10 * time.Second), HostKnown: true,
		MemTotalMB: 8192, MemAvailableMB: 3788, CPUCount: 4, Load1: 0.4}

	var v creatorv1.Server
	a.adviseServer(&v, known)
	if !v.HostKnown || !v.SuggestedKnown || v.SuggestedCapacity != 46 || v.SuggestedReason == "" {
		t.Fatalf("known server: %+v", v)
	}

	silent := known
	silent.LastSeen = now.Add(-time.Hour)
	v = creatorv1.Server{}
	a.adviseServer(&v, silent)
	if v.HostKnown || v.SuggestedKnown || v.SuggestedReason == "" {
		t.Fatalf("a silent server must read as unknown: %+v", v)
	}

	old := known
	old.HostKnown = false
	v = creatorv1.Server{}
	a.adviseServer(&v, old)
	if v.SuggestedKnown || v.SuggestedCapacity != 0 {
		t.Fatalf("an old agent must read as unknown: %+v", v)
	}
}
