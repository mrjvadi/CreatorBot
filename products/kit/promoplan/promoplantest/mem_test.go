package promoplantest_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/promoplan"
	"github.com/mrjvadi/products/kit/promoplan/promoplantest"
)

func TestTheMemoryStoreKeepsDropsAndExtendsLikeTheDatabaseOne(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	m := promoplantest.New(
		promoplan.Stored{Provider: "a", Rev: 1, ValidUntil: now.Add(time.Hour)},
		promoplan.Stored{Provider: "b", Rev: 2, ValidUntil: now.Add(-time.Hour)})
	if err := m.DropExpired(ctx, now); err != nil {
		t.Fatal(err)
	}
	if all, _ := m.All(ctx); len(all) != 1 || all[0].Provider != "a" {
		t.Fatal(all)
	}
	if ok, _ := m.Extend(ctx, "a", 9, now, now); ok {
		t.Fatal("extended a plan at another rev")
	}
	if ok, _ := m.Extend(ctx, "a", 1, now.Add(48*time.Hour), now); !ok {
		t.Fatal("did not extend")
	}
	_ = m.Retain(ctx, nil)
	if all, _ := m.All(ctx); len(all) != 0 {
		t.Fatal(all)
	}
}
