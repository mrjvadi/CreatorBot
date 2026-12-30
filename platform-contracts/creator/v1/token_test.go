package creatorv1

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const goodToken = "123456789:AAFexampleexampleexampleexample_-abcd"

func goodSet() SetInstanceToken {
	return SetInstanceToken{Caller: Caller{ServiceID: "panel", ServiceKey: "k"}, User: "user:7", Instance: "inst_1",
		Token: goodToken, Username: "new_files_bot", Key: "k1"}
}

func TestSetInstanceTokenValidate(t *testing.T) {
	if err := goodSet().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*SetInstanceToken){
		"user":     func(r *SetInstanceToken) { r.User = "7" },
		"instance": func(r *SetInstanceToken) { r.Instance = "" },
		"token":    func(r *SetInstanceToken) { r.Token = "not-a-token" },
		"username": func(r *SetInstanceToken) { r.Username = "" },
		"key":      func(r *SetInstanceToken) { r.Key = "" },
		"caller":   func(r *SetInstanceToken) { r.Caller = Caller{} },
	} {
		r := goodSet()
		mut(&r)
		err := r.Validate()
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), goodToken) {
			t.Errorf("%s: the error carries the token: %v", name, err)
		}
	}
	r := goodSet()
	r.Token = "1:" + strings.Repeat("a", 200)
	if err := r.Validate(); err == nil {
		t.Error("an oversized token was accepted")
	}
}

func TestTheTokenNeverReachesAPrintOrALogLine(t *testing.T) {
	r := goodSet()
	for _, s := range []string{fmt.Sprint(r), fmt.Sprintf("%v", r), fmt.Sprintf("%+v", r), fmt.Sprintf("%#v", r), fmt.Sprintf("%s", r), fmt.Sprint(&r)} {
		if strings.Contains(s, "AAFexample") {
			t.Errorf("print leaked the token: %s", s)
		}
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("req", "req", r)
	slog.New(slog.NewTextHandler(&buf, nil)).Info("req", "req", r)
	if strings.Contains(buf.String(), "AAFexample") {
		t.Errorf("slog leaked the token: %s", buf.String())
	}
}

func TestTokenReasonsAreStable(t *testing.T) {
	for want, got := range map[string]string{"bad_token": ReasonBadToken, "swap_in_progress": ReasonSwapInProgress,
		"swap_limit": ReasonSwapLimit, "swap_unavailable": ReasonSwapUnavailable,
		"svc.v1.creator.instance.token": SubjInstanceToken, "svc.v1.creator.instance.token.set": SubjInstanceTokenSet} {
		if want != got {
			t.Errorf("%q changed to %q", want, got)
		}
	}
}
