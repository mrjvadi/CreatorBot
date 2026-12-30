package agentv1

import (
	"encoding/json"
	"testing"
	"time"
)

var ok = Caller{ServiceID: "creator", ServiceKey: "k"}

func good() ProvisionRequest {
	return ProvisionRequest{
		Caller: ok, Key: "purchase:1:provision", Instance: "inst:1", Server: "srv-1",
		ArtifactRef: "registry/echo@sha256:abc", Owner: "user:1",
		Product: "echo", Version: "1.0.0", Subscription: "sub:1",
		Settings: json.RawMessage(`{"bot_token":"x"}`), Free: true, PlatformSlots: 1,
	}
}

func TestSubject(t *testing.T) {
	if got := Subject("srv-1", CmdProvision); got != "svc.v1.agent.srv-1.provision" {
		t.Fatal(got)
	}
}

func TestProvisionValidate(t *testing.T) {
	if err := good().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*ProvisionRequest){
		"no key":       func(r *ProvisionRequest) { r.Key = "" },
		"no instance":  func(r *ProvisionRequest) { r.Instance = "" },
		"no server":    func(r *ProvisionRequest) { r.Server = "" },
		"tag not hash": func(r *ProvisionRequest) { r.ArtifactRef = "registry/echo:latest" },
		"no owner":     func(r *ProvisionRequest) { r.Owner = "" },
		"no product":   func(r *ProvisionRequest) { r.Product = "" },
		"slots":        func(r *ProvisionRequest) { r.PlatformSlots = 11 },
		"free no slot": func(r *ProvisionRequest) { r.Free = true; r.PlatformSlots = 0 },
		"bad settings": func(r *ProvisionRequest) { r.Settings = json.RawMessage(`{`) },
		"memory":       func(r *ProvisionRequest) { r.MemoryMB = -1 },
		"no caller":    func(r *ProvisionRequest) { r.Caller = Caller{} },
	}
	for name, mut := range cases {
		r := good()
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A paid instance may carry no platform slot; settings may be absent.
	r := good()
	r.Free, r.PlatformSlots, r.Settings = false, 0, nil
	if err := r.Validate(); err != nil {
		t.Error(err)
	}
}

func TestOtherValidators(t *testing.T) {
	if err := (TeardownRequest{Caller: ok, Key: "k", Instance: "i"}).Validate(); err != nil {
		t.Error(err)
	}
	if (TeardownRequest{Caller: ok, Instance: "i"}).Validate() == nil {
		t.Error("teardown without key accepted")
	}
	if (StatusRequest{Caller: ok}).Validate() == nil {
		t.Error("status without instance accepted")
	}
	h := Heartbeat{Server: "srv-1", Capacity: 10, Used: 2, Images: []string{"a@sha256:1"}, At: time.Now()}
	if err := h.Validate(); err != nil {
		t.Error(err)
	}
	if !h.Holds("a@sha256:1") || h.Holds("b@sha256:2") {
		t.Error("Holds")
	}
	for name, bad := range map[string]Heartbeat{
		"dotted server": {Server: "a.b", At: time.Now()},
		"no at":         {Server: "a"},
		"negative":      {Server: "a", Used: -1, At: time.Now()},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReconfigureValidate(t *testing.T) {
	base := ReconfigureRequest{Caller: ok, Key: "dom:1", Instance: "inst:a", PublicURL: "https://vpn.example.com"}
	if err := base.Validate(); err != nil {
		t.Fatalf("a well-formed reconfigure was refused: %v", err)
	}
	cleared := base
	cleared.PublicURL = ""
	if err := cleared.Validate(); err != nil {
		t.Fatalf("clearing the public URL must be allowed: %v", err)
	}
	for name, mut := range map[string]func(*ReconfigureRequest){
		"no key":      func(r *ReconfigureRequest) { r.Key = "" },
		"no instance": func(r *ReconfigureRequest) { r.Instance = "" },
		"no caller":   func(r *ReconfigureRequest) { r.Caller = Caller{} },
		"relative":    func(r *ReconfigureRequest) { r.PublicURL = "vpn.example.com" },
		"ftp":         func(r *ReconfigureRequest) { r.PublicURL = "ftp://vpn.example.com" },
		"query":       func(r *ReconfigureRequest) { r.PublicURL = "https://vpn.example.com/?a=1" },
		"fragment":    func(r *ReconfigureRequest) { r.PublicURL = "https://vpn.example.com/#x" },
		"credentials": func(r *ReconfigureRequest) { r.PublicURL = "https://u:p@vpn.example.com" },
	} {
		r := base
		mut(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAProvisionWithABadPublicURLIsRefused(t *testing.T) {
	r := good()
	r.PublicURL = "javascript:alert(1)"
	if err := r.Validate(); err == nil {
		t.Fatal("a non-http public URL was accepted")
	}
	r.PublicURL = "https://k3x9.examplebots.com"
	if err := r.Validate(); err != nil {
		t.Fatalf("a good public URL was refused: %v", err)
	}
}

func TestHeartbeatHostFacts(t *testing.T) {
	base := Heartbeat{Server: "s", At: time.Now()}
	if base.HostKnown() {
		t.Fatal("an old agent's heartbeat must read as unknown")
	}
	base.MemTotalMB, base.MemAvailableMB, base.CPUCount, base.Load1 = 8000, 3700, 4, 0.5
	if !base.HostKnown() || base.Validate() != nil {
		t.Fatal("complete facts must be known and valid")
	}
	bad := base
	bad.Load1 = -1
	if bad.Validate() == nil {
		t.Fatal("negative load must be refused")
	}
	// older readers ignore the new fields; older writers omit them
	var old Heartbeat
	if err := json.Unmarshal([]byte(`{"server":"s","at":"2026-01-01T00:00:00Z"}`), &old); err != nil || old.HostKnown() {
		t.Fatal("old payload must decode as unknown")
	}
}
