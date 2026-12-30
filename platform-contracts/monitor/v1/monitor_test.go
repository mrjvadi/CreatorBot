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
	ok := monitorv1.ObserveRequest{Caller: agentv1.Caller{ServiceID: "monitor", ServiceKey: "k"}}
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
