package servicekey

import "testing"

func TestDeriveIsStable(t *testing.T) {
	a, b := Derive("s", "panel"), Derive("s", "panel")
	if a != b || len(a) != 64 {
		t.Fatal(a, b)
	}
	if Derive("s", "wallet") == a || Derive("t", "panel") == a {
		t.Fatal("keys collide")
	}
}
