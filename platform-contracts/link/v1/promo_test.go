package linkv1

import (
	"errors"
	"strings"
	"testing"
)

// These strings pin the promo bodies' wire; change them only with a new version.
func TestPromoBodiesKeepTheirWire(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"plan request", PlanRequest{Rev: 7}, `{"rev":7}`},
		{"plan", Plan{Rev: 3, ValidUntil: 1700000000000, Buttons: []PlanButton{{
			ID: 5, ChatID: -1001, Title: "News", URL: "https://t.me/news", Style: StylePrimary, Mandatory: true, Priority: 2,
			Windows: []Window{{Days: 0x7f, From: 1320, To: 60}}, StartsAt: 1, EndsAt: 2}}},
			`{"rev":3,"unchanged":false,"valid_until":1700000000000,"buttons":[{"id":5,"chat_id":-1001,"title":"News","url":"https://t.me/news","style":"primary","mandatory":true,"priority":2,"windows":[{"days":127,"from":1320,"to":60}],"starts_at":1,"ends_at":2}]}`},
		{"unchanged", Plan{Rev: 3, Unchanged: true, ValidUntil: 9}, `{"rev":3,"unchanged":true,"valid_until":9,"buttons":null}`},
		{"plan with a cap", Plan{Rev: 3, ValidUntil: 9, MaxButtons: 4}, `{"rev":3,"unchanged":false,"valid_until":9,"buttons":null,"max_buttons":4}`},
		{"invite", InviteBody{ChatID: -100, Name: "p1b2"}, `{"chat_id":-100,"name":"p1b2"}`},
		{"invite result", InviteResult{URL: "https://t.me/+x"}, `{"url":"https://t.me/+x"}`},
		{"stats", StatsBody{Names: []string{"p1b2"}, FromDay: "2026-12-01"}, `{"names":["p1b2"],"from_day":"2026-12-01"}`},
		{"stats result", StatsResult{Rows: []StatRow{{Name: "p1b2", Day: "2026-12-01", Joined: 4, Left: 1}}},
			`{"rows":[{"name":"p1b2","day":"2026-12-01","joined":4,"left":1}]}`},
	}
	for _, c := range cases {
		got, err := EncodeBody(c.v)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: got %s (%v), want %s", c.name, got, err, c.want)
		}
	}
}

func TestPromoOpsAreValidSubjects(t *testing.T) {
	for _, op := range []string{OpPromoPlan, OpMemberInvite, OpMemberStats} {
		if !ValidOp(op) {
			t.Errorf("%s is not a valid op", op)
		}
		addr, back, ok := ParseSubject(Subject(Address("x"), op))
		if !ok || back != op || addr != Address("x") {
			t.Errorf("%s does not survive its subject", op)
		}
	}
}

func okButton() PlanButton {
	return PlanButton{ID: 1, ChatID: -100, Title: "T", URL: "https://t.me/x", Windows: []Window{{Days: 1, From: 0, To: 0}}}
}

func TestAPlanThatCannotBeAppliedIsRefused(t *testing.T) {
	mod := func(f func(*PlanButton)) Plan { b := okButton(); f(&b); return Plan{Buttons: []PlanButton{b}} }
	many := Plan{}
	for i := 1; i <= MaxPlanButtons+1; i++ {
		b := okButton()
		b.ID = int64(i)
		many.Buttons = append(many.Buttons, b)
	}
	bad := map[string]Plan{
		"negative rev":       {Rev: -1},
		"unchanged + button": {Unchanged: true, Buttons: []PlanButton{okButton()}},
		"too many buttons":   many,
		"negative cap":       {MaxButtons: -1},
		"cap above the max":  {MaxButtons: MaxPlanButtons + 1},
		"duplicate id":       {Buttons: []PlanButton{okButton(), okButton()}},
		"zero id":            mod(func(b *PlanButton) { b.ID = 0 }),
		"positive chat":      mod(func(b *PlanButton) { b.ChatID = 5 }),
		"mandatory no chat":  mod(func(b *PlanButton) { b.ChatID = 0; b.Mandatory = true }),
		"empty title":        mod(func(b *PlanButton) { b.Title = " " }),
		"long title":         mod(func(b *PlanButton) { b.Title = strings.Repeat("ا", MaxButtonTitle+1) }),
		"http url":           mod(func(b *PlanButton) { b.URL = "http://t.me/x" }),
		"other host":         mod(func(b *PlanButton) { b.URL = "https://example.com/x" }),
		"bare prefix":        mod(func(b *PlanButton) { b.URL = "https://t.me/" }),
		"url with space":     mod(func(b *PlanButton) { b.URL = "https://t.me/a b" }),
		"unknown style":      mod(func(b *PlanButton) { b.Style = "red" }),
		"reversed dates":     mod(func(b *PlanButton) { b.StartsAt, b.EndsAt = 5, 3 }),
		"empty day mask":     mod(func(b *PlanButton) { b.Windows = []Window{{Days: 0}} }),
		"day bit 7":          mod(func(b *PlanButton) { b.Windows = []Window{{Days: 128}} }),
		"minute 1440":        mod(func(b *PlanButton) { b.Windows = []Window{{Days: 1, To: 1440}} }),
		"eight windows": mod(func(b *PlanButton) {
			b.Windows = make([]Window, 8)
			for i := range b.Windows {
				b.Windows[i].Days = 1
			}
		}),
	}
	for name, p := range bad {
		if err := p.Validate(); !errors.Is(err, ErrBadBody) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := []Plan{{}, {MaxButtons: MaxPlanButtons}, {Rev: 2, Unchanged: true, ValidUntil: 5}, {Buttons: []PlanButton{okButton()}},
		mod(func(b *PlanButton) { b.URL = "tg://resolve?domain=x"; b.ChatID = 0 })}
	for i, p := range good {
		if err := p.Validate(); err != nil {
			t.Errorf("good plan %d: %v", i, err)
		}
	}
}

func TestInviteAndStatsBodiesRefuseWhatTheCountersCannotCarry(t *testing.T) {
	badInv := []InviteBody{{ChatID: 5, Name: "a"}, {ChatID: -1, Name: ""}, {ChatID: -1, Name: "A"},
		{ChatID: -1, Name: strings.Repeat("a", 33)}, {ChatID: -1, Name: "a-b"}}
	for _, b := range badInv {
		if err := b.Validate(); !errors.Is(err, ErrBadBody) {
			t.Errorf("%+v: %v", b, err)
		}
	}
	if err := (InviteBody{ChatID: -1, Name: "p1b2"}).Validate(); err != nil {
		t.Error(err)
	}
	names := make([]string, MaxStatNames+1)
	for i := range names {
		names[i] = "a"
	}
	badStats := []StatsBody{{FromDay: "2026-12-01"}, {Names: names, FromDay: "2026-12-01"},
		{Names: []string{"a"}, FromDay: "2026-13-01"}, {Names: []string{"A"}, FromDay: "2026-12-01"}, {Names: []string{"a"}}}
	for _, b := range badStats {
		if err := b.Validate(); !errors.Is(err, ErrBadBody) {
			t.Errorf("%+v: %v", b, err)
		}
	}
	if err := (StatsBody{Names: names[:MaxStatNames], FromDay: "2026-12-01"}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (StatsResult{Rows: []StatRow{{Name: "a", Day: "x"}}}).Validate(); !errors.Is(err, ErrBadBody) {
		t.Error(err)
	}
	if err := (InviteResult{URL: "http://x"}).Validate(); !errors.Is(err, ErrBadBody) {
		t.Error(err)
	}
	if err := (PlanRequest{Rev: -1}).Validate(); !errors.Is(err, ErrBadBody) {
		t.Error(err)
	}
}
