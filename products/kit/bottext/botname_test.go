package bottext

import (
	"slices"
	"testing"
)

func TestTheBotsOwnNameIsTheSampleWhenKnown(t *testing.T) {
	reg := Registry{Globals: UserVars()}
	text := Text{Key: "t"}
	for name, want := range map[string]string{"": "فروشگاه پرنده", "ربات من": "ربات من"} {
		p := newPage(&Book{botName: name}, "fa", reg)
		vars := p.shown(text)
		i := slices.IndexFunc(vars, func(v Var) bool { return v.Name == "bot_name" })
		if i < 0 || vars[i].Sample != want {
			t.Errorf("name %q: %+v", name, vars)
		}
	}
	if reg.Globals[3].Sample != "فروشگاه پرنده" {
		t.Error("the declaration was changed")
	}
}
