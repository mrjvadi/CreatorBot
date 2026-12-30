package bot

import (
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// What members said without calling the agent is held in memory only: the last
// few lines of a group, for half an hour, as context for the next call. It is
// never stored and never logged.
const (
	contextLines  = 20
	contextFor    = 30 * time.Minute
	contextGroups = 500
)

// How much of what others wrote goes into a prompt, which every step of a run
// sends again: all the lines of a group, one of them, and a quoted message.
const (
	allSaidRunes = 500
	saidRunes    = 140
	quotedRunes  = 1500
)

// newest are the latest lines that fit a prompt, oldest first.
func newest(lines []string) []string {
	var out []string
	size := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := short(lines[i], saidRunes)
		if size += utf8.RuneCountInString(line); size > allSaidRunes {
			break
		}
		out = append(out, line)
	}
	slices.Reverse(out)
	return out
}

type said struct {
	at   time.Time
	line string
}

type overheard struct {
	mu sync.Mutex
	m  map[int64][]said
}

func newOverheard() *overheard { return &overheard{m: map[int64][]said{}} }

func short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > n {
		r = append(r[:n], '…')
	}
	return string(r)
}

func (o *overheard) add(group int64, name, text string, now time.Time) {
	if strings.TrimSpace(text) == "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.m[group]; !ok && len(o.m) >= contextGroups {
		for k := range o.m {
			delete(o.m, k)
			break
		}
	}
	list := o.m[group]
	list = append(list, said{now, short(name, 30) + ": " + short(text, 500)})
	o.m[group] = list[max(len(list)-contextLines, 0):]
}

// recent is the lines still fresh, oldest first.
func (o *overheard) recent(group int64, now time.Time) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for _, s := range o.m[group] {
		if now.Sub(s.at) <= contextFor {
			out = append(out, s.line)
		}
	}
	return out
}

func (o *overheard) drop(group int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.m, group)
}
