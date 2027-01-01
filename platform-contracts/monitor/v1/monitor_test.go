package monitorv1_test

import (
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

func TestTheObserveSubjectIsOneServersOwn(t *testing.T) {
	if got := monitorv1.ObserveSubject("s1"); got != "svc.v1.agent.s1.observe" {
		t.Fatalf("subject %q", got)
	}
}

func TestAnObserveRequestNeedsACallerAndBoundedMarks(t *testing.T) {
	ok := monitorv1.ObserveRequest{Caller: agentv1.Caller{ServiceID: "monitor"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (monitorv1.ObserveRequest{}).Validate(); err == nil {
		t.Fatal("no caller accepted")
	}
	ok.Marks = map[string]time.Time{}
	for i := range monitorv1.MaxMarks + 1 {
		ok.Marks[strings.Repeat("x", 1+i%7)+time.Duration(i).String()] = time.Time{}
	}
	if err := ok.Validate(); err == nil {
		t.Fatal("too many marks accepted")
	}
}

func TestEveryOperationIsUnderTheMonitorPrefix(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range monitorv1.AllSubjects() {
		if !strings.HasPrefix(s, "svc.v1.monitor.") || seen[s] {
			t.Fatalf("bad or repeated subject %q", s)
		}
		seen[s] = true
	}
}

func TestAMuteIsOneOfTheOfferedPeriods(t *testing.T) {
	for _, h := range []int{0, 1, 8, 24} {
		if err := (monitorv1.MuteAlert{Hours: h}).Validate(); err != nil {
			t.Fatal(h, err)
		}
	}
	for _, h := range []int{-1, 2, 1000} {
		if (monitorv1.MuteAlert{Hours: h}).Validate() == nil {
			t.Fatal(h, "accepted")
		}
	}
}

func TestALoginEventNamesOnlyWhatWasVerified(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	ok := monitorv1.LoginEvent{Caller: agentv1.Caller{ServiceID: "panel"},
		Outcome: monitorv1.LoginSuccess, Method: monitorv1.LoginTelegram,
		TelegramID: 100, Name: "A", Username: "a_user", At: now}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	fail := monitorv1.LoginEvent{Caller: agentv1.Caller{ServiceID: "panel"},
		Outcome: monitorv1.LoginFailure, Method: monitorv1.LoginPassword,
		Reason: monitorv1.LoginReasonBadPassword, TelegramID: 100, Claimed: true, At: now}
	if err := fail.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []monitorv1.LoginEvent{
		{Caller: ok.Caller, Outcome: "maybe", Method: monitorv1.LoginTelegram, TelegramID: 1, At: now},
		{Caller: ok.Caller, Outcome: monitorv1.LoginSuccess, Method: "carrier_pigeon", TelegramID: 1, At: now},
		{Caller: ok.Caller, Outcome: monitorv1.LoginSuccess, Method: monitorv1.LoginTelegram, At: now},
		// A failure must not attribute an unverified identity or name.
		{Caller: ok.Caller, Outcome: monitorv1.LoginFailure, Method: monitorv1.LoginTelegram,
			Reason: monitorv1.LoginReasonUnverified, TelegramID: 100, At: now},
		{Caller: ok.Caller, Outcome: monitorv1.LoginFailure, Method: monitorv1.LoginTelegram,
			Reason: monitorv1.LoginReasonUnverified, Name: "Forged", At: now},
		{Caller: ok.Caller, Outcome: monitorv1.LoginFailure, Method: monitorv1.LoginPassword,
			Reason: "the password was hunter2", At: now},
		{Caller: ok.Caller, Outcome: monitorv1.LoginSuccess, Method: monitorv1.LoginTelegram,
			TelegramID: 1, Name: strings.Repeat("x", 65), At: now},
	}
	for i, e := range bad {
		if err := e.Validate(); err == nil {
			t.Errorf("bad event %d accepted: %+v", i, e)
		}
	}
}
