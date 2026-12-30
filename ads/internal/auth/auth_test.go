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
