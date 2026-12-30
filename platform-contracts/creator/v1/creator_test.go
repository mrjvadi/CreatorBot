package creatorv1

import (
	"encoding/json"
	"strings"
	"testing"
)

var ok = Caller{ServiceID: "hub", ServiceKey: "k"}

func TestCallerValidate(t *testing.T) {
	cases := []struct {
		c    Caller
		want string
	}{
		{ok, ""},
		{Caller{ServiceKey: "k"}, "service_id"},
		{Caller{ServiceID: "a b", ServiceKey: "k"}, "service_id"},
		{Caller{ServiceID: "hub"}, "service_key"},
	}
	for _, c := range cases {
		err := c.c.Validate()
		if c.want == "" && err != nil {
			t.Errorf("%+v: unexpected %v", c.c, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: want %q, got %v", c.c, c.want, err)
		}
	}
}

func TestPurchaseRequestValidate(t *testing.T) {
	good := PurchaseRequest{Caller: ok, User: "user:1", Plan: "p", Key: "form-1", Title: "My bot", Settings: json.RawMessage(`{"bot_token":"x"}`)}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]PurchaseRequest{
		"no caller": {User: "user:1", Plan: "p", Key: "k"},
		"user kind": {Caller: ok, User: "1", Plan: "p", Key: "k"},
		"no plan":   {Caller: ok, User: "user:1", Key: "k"},
		"no key":    {Caller: ok, User: "user:1", Plan: "p"},
		"title":     {Caller: ok, User: "user:1", Plan: "p", Key: "k", Title: strings.Repeat("x", 81)},
		"settings":  {Caller: ok, User: "user:1", Plan: "p", Key: "k", Settings: json.RawMessage(`{`)},
		"too large": {Caller: ok, User: "user:1", Plan: "p", Key: "k", Settings: json.RawMessage(`"` + strings.Repeat("x", 17<<10) + `"`)},
	}
	for name, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Empty settings are fine: a renewal-shaped or settings-free product.
	if err := (PurchaseRequest{Caller: ok, User: "user:1", Plan: "p", Key: "k"}).Validate(); err != nil {
		t.Errorf("empty settings refused: %v", err)
	}
}

func TestOtherValidators(t *testing.T) {
	if err := (ForUser{Caller: ok, User: "user:9"}).Validate(); err != nil {
		t.Error(err)
	}
	if (ForUser{Caller: ok, User: "svc:9"}).Validate() == nil {
		t.Error("ForUser accepted a non-user party")
	}
	if err := (RenewRequest{Caller: ok, User: "user:9", Instance: "inst", Key: "k"}).Validate(); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]RenewRequest{
		"no instance": {Caller: ok, User: "user:9", Key: "k"},
		"no key":      {Caller: ok, User: "user:9", Instance: "i"},
	} {
		if r.Validate() == nil {
			t.Errorf("renew %s: accepted", name)
		}
	}
	if err := (TopupRequest{Caller: ok, User: "user:9", Amount: Money{"IRR", 1000}, Method: "card"}).Validate(); err != nil {
		t.Error(err)
	}
	for name, r := range map[string]TopupRequest{
		"negative":  {Caller: ok, User: "user:9", Amount: Money{"IRR", -5}, Method: "card"},
		"zero":      {Caller: ok, User: "user:9", Amount: Money{"IRR", 0}, Method: "card"},
		"no asset":  {Caller: ok, User: "user:9", Amount: Money{"", 5}, Method: "card"},
		"no method": {Caller: ok, User: "user:9", Amount: Money{"IRR", 5}},
		"reference": {Caller: ok, User: "user:9", Amount: Money{"IRR", 5}, Method: "card", Reference: strings.Repeat("r", 201)},
	} {
		if r.Validate() == nil {
			t.Errorf("topup %s: accepted", name)
		}
	}
}

// The wire shape is the contract: a field renamed here breaks every caller.
func TestWireNames(t *testing.T) {
	b, _ := json.Marshal(Instance{ID: "i", PlatformSlots: 2, Free: true})
	for _, want := range []string{`"platform_slots":2`, `"free":true`, `"plan_version"`, `"health"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("instance wire lacks %s: %s", want, b)
		}
	}
	b, _ = json.Marshal(Plan{Free: true, PlatformSlots: 1})
	if !strings.Contains(string(b), `"platform_slots":1`) {
		t.Errorf("plan wire: %s", b)
	}
}

func TestDomainRequestValidate(t *testing.T) {
	c := Caller{ServiceID: "panel", ServiceKey: "k"}
	good := DomainRequest{Caller: c, User: "user:1", Instance: "inst:a", Host: "vpn.customer.com"}
	if err := good.Validate(); err != nil {
		t.Fatalf("a well-formed domain request was refused: %v", err)
	}
	for name, host := range map[string]string{
		"empty":    "",
		"wildcard": "*.customer.com",
		"url":      "https://vpn.customer.com",
		"port":     "vpn.customer.com:443",
		"path":     "vpn.customer.com/x",
		"space":    "vpn customer.com",
		"userinfo": "a@vpn.customer.com",
	} {
		r := good
		r.Host = host
		if err := r.Validate(); err == nil {
			t.Errorf("%s host %q was accepted", name, host)
		}
	}
	noUser := good
	noUser.User = ""
	if err := noUser.Validate(); err == nil {
		t.Error("a domain request without its owner was accepted")
	}
}

func TestEdgeHostRequestNeedsAHostAndACaller(t *testing.T) {
	if err := (EdgeHostRequest{Host: "a.example"}).Validate(); err == nil {
		t.Error("no caller accepted")
	}
	if err := (EdgeHostRequest{Caller: Caller{ServiceID: "edge", ServiceKey: "k"}}).Validate(); err == nil {
		t.Error("no host accepted")
	}
}
