package memberv1

import (
	"strings"
	"testing"
)

func TestLinkRequests(t *testing.T) {
	good := LinkCreateRequest{Caller: "ads", ChatID: -77, Name: "pub:1:-5"}
	if good.Validate() != nil {
		t.Fatal("good refused")
	}
	for name, r := range map[string]LinkCreateRequest{
		"caller": {ChatID: -77, Name: "n"}, "chat": {Caller: "ads", Name: "n"},
		"name": {Caller: "ads", ChatID: 1, Name: " "}, "long": {Caller: "ads", ChatID: 1, Name: strings.Repeat("x", MaxLinkName+1)},
	} {
		if r.Validate() == nil {
			t.Errorf("create %s accepted", name)
		}
	}
	rv := LinkRevokeRequest{Caller: "ads", ChatID: -77, URL: "https://t.me/+abc"}
	if rv.Validate() != nil {
		t.Fatal("good revoke refused")
	}
	for name, r := range map[string]LinkRevokeRequest{
		"caller": {ChatID: 1, URL: "https://t.me/+a"}, "chat": {Caller: "a", URL: "https://t.me/+a"},
		"url": {Caller: "a", ChatID: 1, URL: "https://evil"},
	} {
		if r.Validate() == nil {
			t.Errorf("revoke %s accepted", name)
		}
	}
	if !strings.HasPrefix(SubjLinkCreate, "svc.v1.member.") || !strings.HasPrefix(SubjLinkRevoke, "svc.v1.member.") {
		t.Error("subjects")
	}
}
