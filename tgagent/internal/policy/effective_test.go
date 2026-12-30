package policy

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mrjvadi/tgagent/internal/toolerr"
)

func wa(s ...string) *[]string { return &s }

func TestEffective(t *testing.T) {
	cases := []struct {
		name       string
		own        Policy
		layers     []Layer
		allow      []string
		callers    []string
		maxNew     int // as returned by MaxRecipients
		flood      int // as returned by FloodCapSeconds
		maxSources []string
	}{
		{name: "own only keeps the default", own: Policy{}, allow: []string{"me"}, maxNew: 10, flood: 60},
		{name: "own only explicit", own: Policy{WriteAllow: wa("@a", "bots"), Callers: []string{"x"}, MaxNewRecipientsPerDay: 5, FloodWaitCapSeconds: 7},
			allow: []string{"@a", "bots"}, callers: []string{"x"}, maxNew: 5, flood: 7, maxSources: []string{"own"}},
		{name: "default plus a tag", own: Policy{}, layers: []Layer{{ID: "t1", WriteAllow: []string{"-100123"}, Callers: []string{"svc"}}},
			allow: []string{"me", "-100123"}, callers: []string{"svc"}, maxNew: 10, flood: 60},
		{name: "explicit empty stays empty plus tag", own: Policy{WriteAllow: wa()}, layers: []Layer{{ID: "t1", WriteAllow: []string{"bots"}}},
			allow: []string{"bots"}, maxNew: 10, flood: 60},
		{name: "several tags union without repeats", own: Policy{WriteAllow: wa("@A"), Callers: []string{"c"}},
			layers: []Layer{{ID: "t1", WriteAllow: []string{"@a", "5"}, Callers: []string{"c", "d"}}, {ID: "t2", WriteAllow: []string{"5", "6"}, Callers: []string{"e"}}},
			allow:  []string{"@A", "5", "6"}, callers: []string{"c", "d", "e"}, maxNew: 10, flood: 60},
		{name: "strictest numeric wins", own: Policy{}, layers: []Layer{{ID: "t1", MaxNewRecipientsPerDay: 30, FloodWaitCapSeconds: 120}, {ID: "t2", MaxNewRecipientsPerDay: 20, FloodWaitCapSeconds: 300}},
			allow: []string{"me"}, maxNew: 20, flood: 120, maxSources: []string{"t2"}},
		{name: "own number beats stricter tag", own: Policy{MaxNewRecipientsPerDay: 50}, layers: []Layer{{ID: "t1", MaxNewRecipientsPerDay: 3}},
			allow: []string{"me"}, maxNew: 50, flood: 60, maxSources: []string{"own"}},
		{name: "zero in a tag is unset", own: Policy{}, layers: []Layer{{ID: "t1", MaxNewRecipientsPerDay: 0}, {ID: "t2", MaxNewRecipientsPerDay: 8}},
			allow: []string{"me"}, maxNew: 8, flood: 60, maxSources: []string{"t2"}},
		{name: "all zero falls to default", own: Policy{}, layers: []Layer{{ID: "t1"}},
			allow: []string{"me"}, maxNew: 10, flood: 60},
		{name: "tie lists both tags", own: Policy{}, layers: []Layer{{ID: "t1", MaxNewRecipientsPerDay: 9}, {ID: "t2", MaxNewRecipientsPerDay: 9}},
			allow: []string{"me"}, maxNew: 9, flood: 60, maxSources: []string{"t1", "t2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Effective(c.own, c.layers)
			got := r.Policy
			if g := got.entries(); !reflect.DeepEqual(g, c.allow) && !(len(g) == 0 && len(c.allow) == 0) {
				t.Errorf("write_allow %v want %v", g, c.allow)
			}
			if !(len(got.Callers) == 0 && len(c.callers) == 0) && !reflect.DeepEqual(got.Callers, c.callers) {
				t.Errorf("callers %v want %v", got.Callers, c.callers)
			}
			if got.MaxRecipients() != c.maxNew || got.FloodCapSeconds() != c.flood {
				t.Errorf("limits %d/%d want %d/%d", got.MaxRecipients(), got.FloodCapSeconds(), c.maxNew, c.flood)
			}
			if c.maxSources != nil && !reflect.DeepEqual(r.Sources.MaxNew, c.maxSources) {
				t.Errorf("sources %v want %v", r.Sources.MaxNew, c.maxSources)
			}
		})
	}
}

func TestEffectiveWithoutLayersIsTheOwnPolicyUntouched(t *testing.T) {
	for _, own := range []Policy{{}, {WriteAllow: wa()}, {WriteAllow: wa("*"), Callers: []string{"a"}, SendFileDirs: []string{"/x"}, MaxNewRecipientsPerDay: 3}} {
		for _, layers := range [][]Layer{nil, {}} {
			got := Effective(own, layers).Policy
			if !reflect.DeepEqual(got, own) {
				t.Errorf("changed: %+v vs %+v", got, own)
			}
			if got.WriteAllow != own.WriteAllow {
				t.Error("write_allow pointer replaced")
			}
		}
	}
}

func TestEffectiveNeverInheritsSendFileDirsAndSources(t *testing.T) {
	own := Policy{SendFileDirs: []string{"/own"}}
	r := Effective(own, []Layer{{ID: "t1", Name: "n", WriteAllow: []string{"-5"}, Callers: []string{"svc"}}})
	if !reflect.DeepEqual(r.Policy.SendFileDirs, []string{"/own"}) {
		t.Fatal(r.Policy.SendFileDirs)
	}
	if !reflect.DeepEqual(r.Sources.WriteAllow["me"], []string{"own"}) || !reflect.DeepEqual(r.Sources.WriteAllow["-5"], []string{"t1"}) ||
		!reflect.DeepEqual(r.Sources.Callers["svc"], []string{"t1"}) {
		t.Fatalf("%+v", r.Sources)
	}
}

func TestEffectiveDoesNotAliasInputs(t *testing.T) {
	base := wa("me")
	own := Policy{WriteAllow: base}
	_ = Effective(own, []Layer{{ID: "t", WriteAllow: []string{"7"}}})
	if len(*base) != 1 {
		t.Fatal("own write_allow was modified")
	}
}

func TestRefusalMessageMentionsTagsOnlyWhenTheyApply(t *testing.T) {
	tgt := Target{Kind: KindUser, ID: 9}
	plain := Default("/d/policy.json").AllowWrite(tgt).(*toolerr.Error)
	if strings.Contains(plain.Message, "tag") || !strings.Contains(plain.Message, "/d/policy.json") {
		t.Fatal(plain.Message)
	}
	eff := Effective(Default("/d/policy.json"), []Layer{{ID: "t1"}}).Policy
	m := eff.AllowWrite(tgt).(*toolerr.Error).Message
	if !strings.Contains(m, "tag") || !strings.Contains(m, "/d/policy.json") {
		t.Fatal(m)
	}
}
