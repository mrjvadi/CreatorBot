package aiv1_test

import (
	"strings"
	"testing"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

func TestSubjectsAreStable(t *testing.T) {
	want := []string{"svc.v1.ai.chat", "svc.v1.ai.status", "svc.v1.ai.owner.status", "svc.v1.ai.owner.set",
		"svc.v1.ai.admin.models", "svc.v1.ai.admin.model.save", "svc.v1.ai.admin.settings",
		"svc.v1.ai.admin.settings.save", "svc.v1.ai.admin.usage"}
	got := aiv1.AllSubjects()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("subjects changed: %v", got)
	}
}

func TestAChatRequestOverABoundIsRefused(t *testing.T) {
	ok := aiv1.ChatRequest{InstanceAuth: aiv1.InstanceAuth{Instance: "i", InstanceKey: "k"}, Key: "a", Model: "m",
		Messages: []aiv1.Message{{Role: aiv1.RoleUser, Content: "x"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*aiv1.ChatRequest){
		"no key":        func(r *aiv1.ChatRequest) { r.Key = "" },
		"long key":      func(r *aiv1.ChatRequest) { r.Key = strings.Repeat("a", aiv1.MaxKeyLen+1) },
		"no messages":   func(r *aiv1.ChatRequest) { r.Messages = nil },
		"many messages": func(r *aiv1.ChatRequest) { r.Messages = make([]aiv1.Message, aiv1.MaxMessages+1) },
		"many tools":    func(r *aiv1.ChatRequest) { r.Tools = make([]aiv1.Tool, aiv1.MaxTools+1) },
		"bad role":      func(r *aiv1.ChatRequest) { r.Messages = []aiv1.Message{{Role: "root"}} },
		"bad schema":    func(r *aiv1.ChatRequest) { r.Tools = []aiv1.Tool{{Name: "a", Parameters: []byte("{")}} },
		"no instance":   func(r *aiv1.ChatRequest) { r.Instance = "" },
	} {
		r := ok
		edit(&r)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAModelWithoutAPriceIsInvalid(t *testing.T) {
	m := aiv1.Model{Alias: "a", Upstream: "u", Model: "m", MaxOutputTokens: 100, OutputNanoUSDPerMTok: 1}
	if m.Validate() == nil {
		t.Fatal("accepted a model with no input price")
	}
}
