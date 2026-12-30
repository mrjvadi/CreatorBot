package api

import (
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

func TestAnAlsoCallerIsAdmittedOnlyWhereItIsNamed(t *testing.T) {
	a := &API{Secret: "secret", Callers: []string{"panel"}}
	who := func(id string) agentv1.Caller {
		return agentv1.Caller{ServiceID: id, ServiceKey: servicekey.Derive("secret", id)}
	}
	if !a.allowed(who("panel")) || !a.allowed(who(nilopsService), nilopsService) {
		t.Error("a caller was refused")
	}
	if a.allowed(who(nilopsService)) || a.allowed(who("ads"), nilopsService) || a.allowed(agentv1.Caller{ServiceID: nilopsService, ServiceKey: "x"}, nilopsService) {
		t.Error("a caller was admitted where it is not named")
	}
}
