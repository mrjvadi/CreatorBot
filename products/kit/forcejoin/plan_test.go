package forcejoin

import (
	"context"
	"testing"

	"github.com/mrjvadi/products/kit/membership"
)

type outMembers struct{}

func (outMembers) Check(context.Context, int64, int64) membership.Result {
	return membership.Result{Verdict: membership.Out}
}

func TestPlanGate(t *testing.T) {
	items := []Item{{ChatID: 1, Title: "lock"}}
	free, _ := New(Config{PlanProvider: func() string { return "free" }, Members: outMembers{}})
	if free.Check(context.Background(), 7, items, CheckOptions{}).Open() {
		t.Fatal("free plan must enforce mandatory join")
	}
	paid, _ := New(Config{PlanProvider: func() string { return "paid" }, Members: outMembers{}})
	if !paid.Check(context.Background(), 7, items, CheckOptions{}).Open() {
		t.Fatal("paid plan must not use mandatory join")
	}
}

func TestPlanGateUnknownOptionalSponsorAndRefresh(t *testing.T) {
	plan := ""
	e, err := New(Config{PlanProvider: func() string { return plan }, Members: outMembers{}})
	if err != nil {
		t.Fatal(err)
	}
	items := []Item{{ChatID: 1}, {ChatID: 2, Optional: true}, {ChatID: 3, PassIfUnverifiable: true}}
	if e.Check(context.Background(), 7, items, CheckOptions{}).Open() {
		t.Fatal("unknown plan must fail closed")
	}
	plan = "paid" // upgrade without restart
	r := e.Check(context.Background(), 7, items, CheckOptions{})
	if len(r.Missing) != 1 || r.Missing[0].ChatID != 3 {
		t.Fatalf("paid: only sponsor enforced, got %+v", r)
	}
	if len(r.Offered) != 2 || r.Offered[1].ChatID != 2 {
		t.Fatalf("paid: optional retained, got %+v", r)
	}
	svc := Service{Plan: "paid"}
	if _, _, err := svc.Add(context.Background(), AddInput{Kind: KindChat, Mode: Mandatory, Ref: "@x"}); err == nil {
		t.Fatal("paid admin mandatory-join setting must be refused")
	}
}
