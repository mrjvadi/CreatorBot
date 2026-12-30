package main

import "testing"

func TestTonAddressShape(t *testing.T) {
	ok := []string{
		"UQDrjaLahLkMB-hMCmkzOyBuHbBZwQ9yJ-hrcrr2l2k8Alsz",
		"0:83dfd552e63729b472fcbcc8c45ebcc6691702558b68ec7527e1ba403a0f31a8",
	}
	for _, a := range ok {
		if !tonAddressRE.MatchString(a) {
			t.Errorf("%q should be accepted", a)
		}
	}
	for _, a := range []string{"", "ton", "UQDrjaLahLkMB-hMCmkzOyBuHbBZ", "<script>"} {
		if tonAddressRE.MatchString(a) {
			t.Errorf("%q should be refused", a)
		}
	}
}
