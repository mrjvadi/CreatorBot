package auth

import (
	"context"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

func as(id string) context.Context { return identity.WithSigner(context.Background(), id) }

func TestSignerAndRoles(t *testing.T) {
	a := New("panel", " ", "")
	if !a.Service(as("panel"), "panel") || !a.Operator(as("panel"), "panel") {
		t.Fatal("the verified hub was refused")
	}
	if !a.Service(as("ads"), "ads") {
		t.Fatal("a verified central service was refused")
	}
	if a.Operator(as("ads"), "ads") {
		t.Fatal("a non-operator got operator access")
	}
	// A claim that is not the verified signer is always refused.
	if a.Service(as("ads"), "panel") || a.Operator(as("ads"), "panel") {
		t.Fatal("a forged caller claim was accepted")
	}
	if a.Service(as("bot_1"), "bot_1") {
		t.Fatal("a product instance was accepted as a caller")
	}
	if a.Service(as("panel"), "") || a.Service(as("pan el"), "pan el") {
		t.Fatal("a malformed caller was accepted")
	}
	if New().Operator(as("panel"), "panel") {
		t.Fatal("with no operators someone was an operator")
	}
}

func TestOnlyNamedServicesAreTheEdge(t *testing.T) {
	a := New("panel").WithEdge("edge", " ", "")
	if !a.Edge(as("edge"), "edge") || !a.Service(as("edge"), "edge") {
		t.Fatal("the verified edge was refused")
	}
	if a.Operator(as("edge"), "edge") {
		t.Fatal("the edge became an operator")
	}
	if a.Edge(as("panel"), "panel") {
		t.Fatal("an operator console was let in as the edge")
	}
	if a.Edge(as("panel"), "edge") {
		t.Fatal("a forged edge claim was accepted")
	}
	if New("panel").Edge(as("edge"), "edge") {
		t.Fatal("with no edge configured someone was the edge")
	}
	if a.Edge(as("bot_7"), "bot_7") {
		t.Fatal("a product instance was let in")
	}
}
