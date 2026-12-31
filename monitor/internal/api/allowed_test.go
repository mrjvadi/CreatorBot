package api

import (
	"context"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
)

func TestAnAlsoCallerIsAdmittedOnlyWhereItIsNamed(t *testing.T) {
	a := &API{Callers: []string{"panel"}}
	who := func(id string) (context.Context, agentv1.Caller) {
		return identity.WithSigner(context.Background(), id), agentv1.Caller{ServiceID: id}
	}
	ctx, c := who("panel")
	if !a.allowed(ctx, c) {
		t.Error("panel was refused")
	}
	ctx, c = who(nilopsService)
	if !a.allowed(ctx, c, nilopsService) {
		t.Error("nilops was refused where named")
	}
	if a.allowed(ctx, c) {
		t.Error("nilops admitted where not named")
	}
	ctx, c = who("ads")
	if a.allowed(ctx, c, nilopsService) {
		t.Error("ads admitted as nilops")
	}
	// A forged claim: signer ads claiming panel.
	if a.allowed(ctx, agentv1.Caller{ServiceID: "panel"}) {
		t.Error("forged panel claim admitted")
	}
}
