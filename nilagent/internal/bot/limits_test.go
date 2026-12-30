package bot

import (
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/settings"
)

func TestSomeoneWhoKeepsFloodingWaitsTenMinutes(t *testing.T) {
	p, now := newPace(), time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ask := func(person int64) bool { return p.allow(group, person, now) }
	for range offences {
		for range personPerMinute {
			if !ask(guest) {
				t.Fatal("within the burst")
			}
		}
		if ask(guest) {
			t.Fatal("over the burst")
		}
		now = now.Add(time.Minute)
	}
	if ask(guest) || !ask(owner) {
		t.Error("the flooder waits, others do not")
	}
	now = now.Add(cooldown - 2*time.Minute)
	if ask(guest) {
		t.Error("still waiting")
	}
	now = now.Add(2 * time.Minute)
	if !ask(guest) {
		t.Error("the wait is over")
	}
}

func TestAllGroupsTogetherHaveOneDailyLimit(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Groups.DailyLimit = 3 })
	for i := range int64(5) {
		chat := tg.Chat{ID: group - i, Type: "supergroup", Title: "g"}
		w.groupSay(tg.Message{MessageID: 1, Chat: chat, Text: "نیل سلام", From: &tg.User{ID: guest + i}})
	}
	if w.calledTimes() != 3 {
		t.Error("asked", w.calledTimes())
	}
	w.change(func(s *settings.Settings) { s.Groups.DailyLimit = 0 })
	w.groupSay(tg.Message{MessageID: 2, Text: "نیل سلام"})
	if w.calledTimes() != 4 {
		t.Error("0 is no limit")
	}
}

func TestFiveHourQuotaSpansPrivateAndGroupAndSparesAdmins(t *testing.T) {
	w := newWorld(t)
	w.change(func(s *settings.Settings) { s.Access.Mode, s.Access.FiveHourLimit = settings.ModeEveryone, 1 })
	w.write(guest, "q")
	w.groupSay(tg.Message{MessageID: 1, Text: "نیل سلام"})
	if w.calledTimes() != 1 {
		t.Fatalf("quota bypassed in group: %d", w.calledTimes())
	}
	for range 2 {
		w.write(owner, "q")
	}
	if w.calledTimes() != 3 {
		t.Fatal("admin quota exemption lost")
	}
	w.now.Add(int64((5 * time.Hour).Seconds()))
	w.write(guest, "q")
	if w.calledTimes() != 4 {
		t.Fatal("five-hour quota did not reset")
	}
}
