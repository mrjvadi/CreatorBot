package run

import (
	"log/slog"
	"strings"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func TestAMalformedSealingKeyIsFinalAndAMissingOneIsNot(t *testing.T) {
	t.Setenv("KIT_BOX_KEY", "not hex")
	if _, err := OpenBox(slog.Default(), "KIT_BOX_KEY"); Code(err) != productv1.ExitConfigInvalid {
		t.Fatalf("a malformed key: %v", err)
	}
	t.Setenv("KIT_BOX_KEY", "")
	box, err := OpenBox(slog.Default(), "KIT_BOX_KEY")
	if err != nil || box.Available() {
		t.Fatal("a missing key must start the bot without a usable box:", err)
	}
	t.Setenv("KIT_BOX_KEY", strings.Repeat("ab", 32))
	if box, err := OpenBox(slog.Default(), "KIT_BOX_KEY"); err != nil || !box.Available() {
		t.Fatal(err)
	}
}

func TestThePanelURLNeedsBothAHostAndAnAdminListener(t *testing.T) {
	cases := []struct {
		inst productv1.Instance
		want string
	}{
		{productv1.Instance{InstanceID: "i1", PanelURL: "https://p.example/", AdminAddr: ":9"}, "https://p.example/go/i1"},
		{productv1.Instance{InstanceID: "i1", PanelURL: "https://p.example"}, ""},
		{productv1.Instance{InstanceID: "i1", AdminAddr: ":9"}, ""},
	}
	for _, c := range cases {
		if got := PanelURL(c.inst); got != c.want {
			t.Errorf("%+v: %q", c.inst, got)
		}
	}
}
