package settings

import (
	"errors"
	"strings"
	"testing"
)

func TestAVersion1DocumentAndBodyKeepWhatTheyDoNotName(t *testing.T) {
	for doc, want := range map[string]string{
		`{"groups":{"enabled":true,"chat_ids":[-100]}}`: GroupsApproved,
		`{"groups":{"enabled":false,"chat_ids":[]}}`:    GroupsAll,
		`{"groups":{"mode":"off","enabled":false}}`:     GroupsOff,
	} {
		s := Default("m")
		if err := Decode([]byte(doc), &s); err != nil || s.Groups.Mode != want || s.Groups.Enabled != (want != GroupsOff) || !s.Features.MarketPrice {
			t.Error(doc, s.Groups, err)
		}
	}
	stored := Default("m")
	stored.Version, stored.Features.MarketPrice = 3, false
	for body, want := range map[string]string{
		`{"version":3,"groups":{"enabled":true,"chat_ids":[]}}`:  GroupsAll,
		`{"version":3,"groups":{"enabled":false,"chat_ids":[]}}`: GroupsOff,
		`{"version":3}`: GroupsAll,
		`{"version":3,"groups":{"mode":"approved","enabled":false}}`: GroupsApproved,
	} {
		got, err := Over([]byte(body), stored)
		if err != nil || got.Groups.Mode != want || got.Features.MarketPrice || got.Version != 3 {
			t.Error(body, got.Groups, got.Features.MarketPrice, err)
		}
	}
	off := stored
	off.Groups.Mode, off.Groups.Enabled = GroupsOff, false
	if got, _ := Over([]byte(`{"groups":{"enabled":true}}`), off); got.Groups.Mode != GroupsApproved {
		t.Error(got.Groups)
	}
	if got, _ := Over([]byte(`{}`), stored); got.Version != 0 {
		t.Error("a body without a version must not pass as current")
	}
}

func TestAGroupCanOnlyNarrowWhatThePlatformAllows(t *testing.T) {
	s := Default("m")
	s.Features.Screenshot = false
	g := DefaultGroup()
	g.Tone, g.Features = "formal", map[string]bool{"web_search": false, "screenshot": true}
	in := s.In(g)
	if in.Features.WebSearch || in.Features.Screenshot || !in.Features.OpenPage || in.Features.Memory || in.Features.Reminders || in.Persona.Tone != "formal" {
		t.Error(in.Features, in.Persona)
	}
	if !s.Features.WebSearch {
		t.Error("the platform's own settings changed")
	}
}

func TestAGroupFieldIsNamedWhenItIsWrong(t *testing.T) {
	for field, breakIt := range map[string]func(*Group){
		"settings.tone":        func(g *Group) { g.Tone = "rude" },
		"settings.aliases":     func(g *Group) { g.Aliases = []string{"two words"} },
		"settings.topics":      func(g *Group) { g.Topics = []string{strings.Repeat("a", 41)} },
		"settings.rules":       func(g *Group) { g.Rules = strings.Repeat("a", 2001) },
		"settings.features":    func(g *Group) { g.Features = map[string]bool{"memory": true} },
		"settings.daily_limit": func(g *Group) { g.DailyLimit = -1 },
	} {
		g := DefaultGroup()
		breakIt(&g)
		var inv *Invalid
		if err := g.Validate(); !errors.As(err, &inv) || inv.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}

func TestTheDefaultNameIsWrittenInTheReadersAlphabet(t *testing.T) {
	p := Default("m").Persona
	if p.NameIn("fa") != NameFA || p.NameIn("en") != NameEN || (Persona{Name: "Sina"}).NameIn("fa") != "Sina" {
		t.Error(p.Name)
	}
}
