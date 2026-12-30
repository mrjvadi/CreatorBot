package settings

import (
	"errors"
	"strings"
	"testing"
)

func TestTheDefaultsAreValidAndClosedToStrangers(t *testing.T) {
	s := Default("aiFree")
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Access.Admits(Who{}) || s.Access.Admits(Who{Allowed: true}) || !s.Access.Admits(Who{Admin: true}) || s.Groups.Mode != GroupsAll {
		t.Error("the default must answer only admins in private, and every group")
	}
}

func TestWhoIsAnswered(t *testing.T) {
	for _, tc := range []struct {
		mode string
		who  Who
		want bool
	}{
		{ModeList, Who{Allowed: true}, true}, {ModeList, Who{}, false}, {ModeList, Who{Allowed: true, Blocked: true}, false},
		{ModeEveryone, Who{}, true}, {ModeEveryone, Who{Blocked: true}, false}, {ModeOwner, Who{Admin: true, Blocked: true}, true},
		{"", Who{}, false},
	} {
		if got := (Access{Mode: tc.mode}).Admits(tc.who); got != tc.want {
			t.Errorf("%s %+v = %v", tc.mode, tc.who, got)
		}
	}
}

func TestEachFieldIsNamedWhenItIsWrong(t *testing.T) {
	for field, breakIt := range map[string]func(*Settings){
		"model":                  func(s *Settings) { s.Model = "" },
		"persona.name":           func(s *Settings) { s.Persona.Name = strings.Repeat("ا", 41) },
		"persona.character":      func(s *Settings) { s.Persona.Character = strings.Repeat("a", 2001) },
		"persona.tone":           func(s *Settings) { s.Persona.Tone = "rude" },
		"persona.language":       func(s *Settings) { s.Persona.Language = "de" },
		"access.mode":            func(s *Settings) { s.Access.Mode = "all" },
		"access.daily_limit":     func(s *Settings) { s.Access.DailyLimit = -1 },
		"access.five_hour_limit": func(s *Settings) { s.Access.FiveHourLimit = -1 },
		"groups.chat_ids":        func(s *Settings) { s.Groups.ChatIDs = []int64{5} },
		"groups.mode":            func(s *Settings) { s.Groups.Mode = "some" },
		"limits.max_steps":       func(s *Settings) { s.Limits.MaxSteps = 0 },
	} {
		s := Default("m")
		breakIt(&s)
		var inv *Invalid
		if err := s.Validate(); !errors.As(err, &inv) || inv.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}
