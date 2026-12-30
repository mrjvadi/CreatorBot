package tgagentv1

import (
	"reflect"
	"strings"
	"testing"
)

func admin() Admin { return Admin{Caller: Caller{ServiceID: "panel", ServiceKey: "k"}, Actor: 42} }

func TestSubjectsAreUniqueVersionedAndPrefixed(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range AllSubjects() {
		if !strings.HasPrefix(s, "svc.v1.tgagent.") {
			t.Errorf("%s: wrong prefix", s)
		}
		if seen[s] {
			t.Errorf("%s duplicated", s)
		}
		seen[s] = true
	}
	for _, s := range AdminSubjects() {
		if !strings.HasPrefix(s, "svc.v1.tgagent.admin.") {
			t.Errorf("%s is not under admin", s)
		}
	}
	if len(AdminSubjects()) != 18 || len(AllSubjects()) != 19 {
		t.Errorf("subject count changed: %d/%d (removing a subject is a breaking change)", len(AdminSubjects()), len(AllSubjects()))
	}
	if strings.HasPrefix(SubjCall, "svc.v1.tgagent.admin.") {
		t.Error("call must not look like an admin subject")
	}
}

func TestEveryAdminRequestNeedsAnActor(t *testing.T) {
	noActor := admin()
	noActor.Actor = 0
	reqs := []interface{ Validate() error }{
		AccountsRequest{Admin: noActor}, AccountRequest{Admin: noActor, Name: "a"},
		RemoveRequest{Admin: noActor, Name: "a", Confirm: "a"}, PolicySetRequest{Admin: noActor, Name: "a"},
		AuditRequest{Admin: noActor, Name: "a"},
		LoginStartRequest{Admin: noActor, Name: "a", APIID: 1, APIHash: "h", Method: LoginMethodQR},
		LoginStepRequest{Admin: noActor, FlowID: "f"},
	}
	for i, r := range reqs {
		if r.Validate() == nil {
			t.Errorf("request %d accepted without actor", i)
		}
	}
	if (AccountsRequest{Admin: admin()}).Validate() != nil {
		t.Error("valid admin request refused")
	}
}

func TestCallValidation(t *testing.T) {
	ok := CallRequest{Caller: Caller{ServiceID: "x", ServiceKey: "k"}, Account: "main", Tool: "get_me"}
	if ok.Validate() != nil {
		t.Fatal("valid call refused")
	}
	for _, bad := range []CallRequest{
		{Caller: Caller{}, Account: "main", Tool: "t"},
		{Caller: ok.Caller, Account: "../x", Tool: "t"},
		{Caller: ok.Caller, Account: "Main", Tool: "t"},
		{Caller: ok.Caller, Account: "main"},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestRemoveNeedsMatchingConfirmation(t *testing.T) {
	if (RemoveRequest{Admin: admin(), Name: "a", Confirm: "b"}).Validate() == nil {
		t.Error("mismatched confirm accepted")
	}
}

func TestLoginStartValidation(t *testing.T) {
	r := LoginStartRequest{Admin: admin(), Name: "a", APIID: 1, APIHash: "h", Method: "sms"}
	if r.Validate() == nil {
		t.Error("unknown method accepted")
	}
	r.Method = LoginMethodPhone
	r.APIHash = ""
	if r.Validate() == nil {
		t.Error("missing api_hash accepted")
	}
}

// The reply types must not be able to carry a secret: no field named like one.
func TestRepliesHaveNoSecretFields(t *testing.T) {
	for _, forbidden := range []string{"phone", "code", "password", "api_hash", "session", "key"} {
		for _, v := range []any{LoginReply{}, AccountSummary{}, AccountReply{}, AccountsReply{}, PolicyGetReply{}, AuditEntry{}, TestReply{}} {
			if hasJSONField(v, forbidden) {
				t.Errorf("%T has a %q field", v, forbidden)
			}
		}
	}
}

func hasJSONField(v any, name string) bool { return walkType(reflect.TypeOf(v), name, 0) }

func walkType(t reflect.Type, name string, depth int) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || depth > 6 {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if tag == name {
			return true
		}
		if walkType(f.Type, name, depth+1) {
			return true
		}
	}
	return false
}
