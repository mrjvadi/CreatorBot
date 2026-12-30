package memberv1

import (
	"encoding/json"
	"testing"
	"time"
)

// These vectors pin the wire: another service reads these exact bytes.
func TestPoolWireIsPinned(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		v    any
		want string
	}{
		{"standing request", StandingRequest{Caller: "ads", ChatID: -1001}, `{"caller":"ads","chat_id":-1001}`},
		{"standing reply", StandingReply{Covered: true, Bots: []BotStanding{{Username: "a_bot", Admin: true, CanInvite: true}}},
			`{"covered":true,"bots":[{"username":"a_bot","admin":true,"can_invite":true}]}`},
		{"suggest request", SuggestRequest{Caller: "ads", N: 3}, `{"caller":"ads","n":3}`},
		{"suggest reply", SuggestReply{Bots: []Suggestion{{Username: "a_bot", Chats: 2, ChecksPerHour: 7, AddURL: AddURL("a_bot")}}},
			`{"bots":[{"username":"a_bot","chats":2,"checks_per_hour":7,"add_url":"https://t.me/a_bot?startchannel\u0026admin=invite_users"}]}`},
		{"standing changed", StandingChanged{ChatID: -1001, Covered: false, At: at},
			`{"chat_id":-1001,"covered":false,"at":"2026-12-18T10:00:00Z"}`},
		{"pool request", PoolRequest{Caller: "panel"}, `{"caller":"panel"}`},
		{"pool reply", PoolReply{Bots: []PoolBot{{Username: "a_bot", Chats: 2, ChecksPerHour: 7, Healthy: true}}},
			`{"bots":[{"username":"a_bot","chats":2,"checks_per_hour":7,"healthy":true}]}`},
	} {
		got, err := json.Marshal(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("%s: wire changed:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

func TestSubjectsArePinned(t *testing.T) {
	for got, want := range map[string]string{
		SubjStanding:        "svc.v1.member.standing",
		SubjSuggest:         "svc.v1.member.suggest",
		SubjStandingChanged: "evt.v1.member.standing.changed",
		SubjAdminPool:       "svc.v1.member.admin.pool",
	} {
		if got != want {
			t.Errorf("subject %q, want %q", got, want)
		}
	}
}

func TestAnAddLinkAsksOnlyForTheInviteRight(t *testing.T) {
	if got, want := AddURL("@my_bot"), "https://t.me/my_bot?startchannel&admin=invite_users"; got != want {
		t.Fatalf("AddURL = %q, want %q", got, want)
	}
}

func TestPoolRequestsNameWhatTheyNeed(t *testing.T) {
	good := []interface{ Validate() error }{
		StandingRequest{Caller: "ads", ChatID: -1}, SuggestRequest{Caller: "ads"}, SuggestRequest{Caller: "ads", N: MaxSuggest},
		PoolRequest{Caller: "panel"}, StandingChanged{ChatID: -1, At: time.Now()},
	}
	for _, v := range good {
		if err := v.Validate(); err != nil {
			t.Errorf("%+v refused: %v", v, err)
		}
	}
	bad := []interface{ Validate() error }{
		StandingRequest{ChatID: -1}, StandingRequest{Caller: "ads"},
		SuggestRequest{}, SuggestRequest{Caller: "ads", N: -1}, SuggestRequest{Caller: "ads", N: MaxSuggest + 1},
		PoolRequest{Caller: " "}, StandingChanged{At: time.Now()}, StandingChanged{ChatID: -1},
	}
	for _, v := range bad {
		if v.Validate() == nil {
			t.Errorf("%+v must be refused", v)
		}
	}
}

func TestASuggestRequestWithoutACountGetsTheDefault(t *testing.T) {
	if got := (SuggestRequest{Caller: "x"}).Count(); got != DefaultSuggest {
		t.Fatalf("Count = %d", got)
	}
	if got := (SuggestRequest{Caller: "x", N: 5}).Count(); got != 5 {
		t.Fatalf("Count = %d", got)
	}
}
