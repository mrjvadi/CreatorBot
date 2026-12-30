package capacity

import (
	"strings"
	"testing"
)

func TestSuggest(t *testing.T) {
	cases := []struct {
		name    string
		f       Facts
		p       Params
		known   bool
		want    int
		high    bool
		contain []string
	}{
		{"old agent", Facts{}, Params{}, false, 0, false, []string{"اطلاعات"}},
		{"zero cores is unknown, not a division", Facts{Known: true, MemAvailableMB: 4000, CPUCount: 0}, Params{}, false, 0, false, nil},
		// 3.7 GB free = 3788 MB; (3788-1024)/60 = 46 -> 0 bots + 46
		{"calm", Facts{Known: true, MemAvailableMB: 3788, CPUCount: 4, Load1: 0.4}, Params{}, true, 46, false, []string{"۳٫۷ گیگ", "۶۰ مگابایت", "۱ گیگ", "۴۶ ربات"}},
		{"existing bots add on top", Facts{Known: true, MemAvailableMB: 1024 + 600, CPUCount: 2, Load1: 0.1, Bots: 5}, Params{}, true, 15, false, nil},
		// ratio 1.4 over 0.7 -> halves 46 -> 23
		{"cpu high", Facts{Known: true, MemAvailableMB: 3788, CPUCount: 2, Load1: 2.8}, Params{}, true, 23, true, []string{"بار CPU بالاست", "۲۳"}},
		{"tiny ram keeps current bots", Facts{Known: true, MemAvailableMB: 300, CPUCount: 2, Load1: 0.1, Bots: 7}, Params{}, true, 7, false, []string{"جای ربات تازه نیست"}},
		{"cpu high never below current bots", Facts{Known: true, MemAvailableMB: 1100, CPUCount: 1, Load1: 9, Bots: 3}, Params{}, true, 3, true, nil},
		{"clamped to max", Facts{Known: true, MemAvailableMB: 900000, CPUCount: 8, Load1: 0}, Params{Max: 50}, true, 50, false, nil},
		{"custom quota", Facts{Known: true, MemAvailableMB: 2024, CPUCount: 2, Load1: 0}, Params{PerBotMB: 100}, true, 10, false, nil},
		{"load exactly at threshold is calm", Facts{Known: true, MemAvailableMB: 3788, CPUCount: 10, Load1: 7}, Params{}, true, 46, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Suggest(c.f, c.p)
			if s.Known != c.known || (c.known && s.Suggested != c.want) || s.CPUHigh != c.high {
				t.Fatalf("got %+v", s)
			}
			if s.Reason == "" {
				t.Fatal("a reason is always given")
			}
			for _, w := range c.contain {
				if !strings.Contains(s.Reason, w) {
					t.Fatalf("reason %q lacks %q", s.Reason, w)
				}
			}
		})
	}
}
