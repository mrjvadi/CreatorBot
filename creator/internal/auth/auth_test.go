package auth

import "testing"

func TestKeysAndRoles(t *testing.T) {
	a := New("secret", "panel", " ", "")
	key := ComputeServiceKey("secret", "panel")

	if !a.Service("panel", key) || !a.Operator("panel", key) {
		t.Fatal("the hub with the right key was refused")
	}
	other := ComputeServiceKey("secret", "ads")
	if !a.Service("ads", other) {
		t.Fatal("a central service with the right key was refused")
	}
	if a.Operator("ads", other) {
		t.Fatal("a non-operator got operator access")
	}
	if a.Service("panel", other) || a.Service("panel", "") || a.Service("pan el", key) {
		t.Fatal("a wrong key was accepted")
	}
	bot := ComputeServiceKey("secret", "bot_1")
	if a.Service("bot_1", bot) {
		t.Fatal("a product instance was accepted as a caller")
	}
	if New("").Service("panel", ComputeServiceKey("", "panel")) {
		t.Fatal("an unconfigured authorizer accepted something")
	}
	if New("").Configured() || !a.Configured() {
		t.Fatal("Configured")
	}
}

func TestOnlyNamedServicesAreTheEdge(t *testing.T) {
	a := New("secret", "panel").WithEdge("edge", " ", "")
	edge := ComputeServiceKey("secret", "edge")
	if !a.Edge("edge", edge) || !a.Service("edge", edge) {
		t.Fatal("the edge with its key was refused")
	}
	if a.Operator("edge", edge) {
		t.Fatal("the edge became an operator")
	}
	hub := ComputeServiceKey("secret", "panel")
	if a.Edge("panel", hub) {
		t.Fatal("an operator console was let in as the edge")
	}
	if a.Edge("edge", hub) || a.Edge("edge", "") {
		t.Fatal("a wrong key was accepted as the edge")
	}
	if New("secret", "panel").Edge("edge", edge) {
		t.Fatal("with no edge configured someone was the edge")
	}
	if a.Edge("bot_7", ComputeServiceKey("secret", "bot_7")) {
		t.Fatal("a product instance was let in")
	}
}
