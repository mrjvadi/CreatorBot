package tgagentv1

import (
	"strings"
	"testing"
)

const tid = "t_0123456789ab"

func TestTagValidation(t *testing.T) {
	ok := TagSaveRequest{Admin: admin(), Name: "گروه ۱", Groups: []TagGroup{{ChatID: -1001, Inviter: "main"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	noActor := ok
	noActor.Actor = 0
	bad := map[string]TagSaveRequest{
		"no actor":         noActor,
		"empty name":       {Admin: admin(), Name: "  "},
		"long name":        {Admin: admin(), Name: strings.Repeat("x", 33)},
		"control char":     {Admin: admin(), Name: "a\nb"},
		"update no ver":    {Admin: admin(), Name: "a", ID: tid},
		"bad id":           {Admin: admin(), Name: "a", ID: "x", Version: 1},
		"positive chat id": {Admin: admin(), Name: "a", Groups: []TagGroup{{ChatID: 5, Inviter: "main"}}},
		"dup group":        {Admin: admin(), Name: "a", Groups: []TagGroup{{ChatID: -5, Inviter: "m"}, {ChatID: -5, Inviter: "m"}}},
		"bad inviter":      {Admin: admin(), Name: "a", Groups: []TagGroup{{ChatID: -5, Inviter: "../x"}}},
		"limit range":      {Admin: admin(), Name: "a", Policy: Policy{MaxNewRecipientsPerDay: 5000}},
	}
	for n, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s accepted", n)
		}
	}
	if !ValidTagName("  تگ شماره ۱  ") || ValidTagName("") {
		t.Error("name check")
	}
}

func TestAccountTagsAndRetryValidation(t *testing.T) {
	good := AccountTagsRequest{Admin: admin(), Accounts: []string{"a", "b"}, Add: []string{tid}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for n, r := range map[string]AccountTagsRequest{
		"no accounts": {Admin: admin(), Add: []string{tid}},
		"dup account": {Admin: admin(), Accounts: []string{"a", "a"}, Add: []string{tid}},
		"nothing":     {Admin: admin(), Accounts: []string{"a"}},
		"add+remove":  {Admin: admin(), Accounts: []string{"a"}, Add: []string{tid}, Remove: []string{tid}},
		"bad tag":     {Admin: admin(), Accounts: []string{"a"}, Add: []string{"zzz"}},
		"bad account": {Admin: admin(), Accounts: []string{"A!"}, Add: []string{tid}},
	} {
		if r.Validate() == nil {
			t.Errorf("%s accepted", n)
		}
	}
	if (JoinRetryRequest{Admin: admin(), TagID: tid}).Validate() != nil || (JoinRetryRequest{Admin: admin(), TagID: "x"}).Validate() == nil {
		t.Error("retry validation")
	}
	if (TagDeleteRequest{Admin: admin(), ID: tid, Version: 0}).Validate() == nil {
		t.Error("delete without version accepted")
	}
	ls := LoginStartRequest{Admin: admin(), Name: "a", APIID: 1, APIHash: "h", Method: LoginMethodQR, Tags: []string{tid, tid}}
	if ls.Validate() == nil {
		t.Error("duplicate login tags accepted")
	}
	ls.Tags = []string{tid}
	if ls.Validate() != nil {
		t.Error("valid login tags refused")
	}
}
