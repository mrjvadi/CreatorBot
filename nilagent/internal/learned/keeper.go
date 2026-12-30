package learned

import (
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
)

// The settings of how rudeness is answered.
const (
	Calm  = "calm"
	Witty = "witty"
	Sharp = "sharp"
)

const (
	// fades is how long rudeness is remembered, pause the first silence.
	fades = time.Hour
	pause = 10 * time.Minute
	// alone is how long somebody is left alone when an administrator says so.
	alone = 24 * time.Hour
	// Flood: up to freely in a minute each is answered, then every other, then
	// every fourth, and beyond most none.
	freely, some, most = 8, 14, 20
	// attempts at the secrets within an hour before the silence.
	attempts = 3
	// steps of answers to rudeness before the silence.
	steps = 3
	// people bounds the memory held.
	people = 5000
)

// Who is one person in one chat.
type Who struct{ Chat, User int64 }

type state struct {
	level, silences, probes  int
	rudeAt, probeAt, seen    time.Time
	silentUntil, probedUntil time.Time
	aloneUntil               time.Time
	recent                   []time.Time
	warned                   bool
	used                     map[int64][]string
}

// Keeper holds, in memory, how each person has been with the agent and which
// answers they already had.
type Keeper struct {
	mu   sync.Mutex
	m    map[Who]*state
	pick func(n int) int
}

// NewKeeper starts with nobody.
func NewKeeper() *Keeper {
	return &Keeper{m: map[Who]*state{}, pick: rand.IntN} //nolint:gosec // which joke is told is no secret
}

func (k *Keeper) of(who Who, now time.Time) *state {
	s := k.m[who]
	if s == nil {
		k.room(now)
		s = &state{used: map[int64][]string{}}
		k.m[who] = s
	}
	s.seen = now
	if s.level > 0 && now.Sub(s.rudeAt) > fades && now.After(s.silentUntil) {
		s.level, s.silences = 0, 0
	}
	if now.Sub(s.probeAt) > fades {
		s.probes = 0
	}
	return s
}

// room makes place for one more: the idle go first, and all when none is.
func (k *Keeper) room(now time.Time) {
	if len(k.m) < people {
		return
	}
	for old, o := range k.m {
		if now.Sub(o.seen) > fades {
			delete(k.m, old)
		}
	}
	if len(k.m) >= people {
		clear(k.m)
	}
}

// Ask is one remembered message to answer.
type Ask struct {
	Who   Who
	Entry Entry
	// Manner is Calm, Witty or Sharp; Name is what the person likes to be
	// called, already with what comes before it, "" for none.
	Manner, Name string
	Now          time.Time
}

// Said is what comes of it. Text is "" when nothing is said; More asks for new
// answers, the person having had most of them.
type Said struct {
	Text string
	More bool
}

// Answer picks what to say to a remembered message: rudeness goes up its steps,
// an apology forgives, and no answer comes again until most were used.
func (k *Keeper) Answer(a Ask) Said {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.of(a.Who, a.Now)
	d := a.Entry.Data
	if d.Rude > 0 {
		return k.rude(s, a)
	}
	if d.Apology {
		s.level, s.silences, s.silentUntil = 0, 0, time.Time{}
	}
	return k.choose(s, a, a.Entry.ID, d.Answers)
}

// Flood counts a message answered without the model and reports whether it is
// answered, and whether to say once that it is not.
func (k *Keeper) Flood(who Who, now time.Time) (answered, notice bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.of(who, now).flood(now)
}

// flood counts a message and reports whether it is answered, and whether to say
// once that it is not.
func (s *state) flood(now time.Time) (answered, notice bool) {
	s.recent = slices.DeleteFunc(s.recent, func(t time.Time) bool { return now.Sub(t) > time.Minute })
	n := len(s.recent) + 1
	if n <= most+1 {
		s.recent = append(s.recent, now)
	}
	switch {
	case n <= freely:
		s.warned = false
		return true, false
	case n <= some && n%2 == 1 || n <= most && n%4 == 0:
		return true, false
	}
	notice = !s.warned
	s.warned = true
	return false, notice
}

// Probed counts an attempt at the secrets and reports whether it still gets an
// answer.
func (k *Keeper) Probed(who Who, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.of(who, now)
	if now.Before(s.probedUntil) {
		return false
	}
	s.probes, s.probeAt = s.probes+1, now
	if s.probes > attempts {
		s.probedUntil = now.Add(pause)
		return false
	}
	return true
}

// rude answers in steps: a comeback, a harder one, a closing line, then silence
// that grows.
func (k *Keeper) rude(s *state, a Ask) Said {
	now := a.Now
	if now.Before(s.aloneUntil) || now.Before(s.silentUntil) {
		return Said{}
	}
	s.level++
	s.rudeAt = now
	if s.level > steps || len(a.Entry.Data.Steps) < steps {
		s.silences++
		s.silentUntil = now.Add(time.Duration(s.silences) * pause)
		return Said{}
	}
	said := k.choose(s, a, a.Entry.ID*10+int64(s.level), a.Entry.Data.Steps[s.level-1])
	said.More = false
	return said
}

// choose takes an answer the person has not had lately: they are all used before
// most come again.
func (k *Keeper) choose(s *state, a Ask, set int64, pool []string) Said {
	if len(pool) == 0 {
		return Said{}
	}
	used := s.used[set]
	unused := func(t string) bool { return !slices.Contains(used, t) }
	keep := len(pool) / 5
	fresh := slices.DeleteFunc(slices.Clone(pool), func(t string) bool { return !unused(t) })
	// Most are used: more are wanted, and the oldest may come again.
	more := len(fresh) <= keep+1
	if len(fresh) <= keep {
		used = used[max(0, len(used)-keep):]
		fresh = slices.DeleteFunc(slices.Clone(pool), func(t string) bool { return !unused(t) })
	}
	got := fresh[k.pick(len(fresh))]
	s.used[set] = append(used, got)
	return Said{Text: strings.ReplaceAll(got, "{n}", a.Name), More: more && len(pool) < MaxAnswers}
}

// LeaveAlone stops answering somebody's rudeness for a day; Forgive wipes it.
func (k *Keeper) LeaveAlone(who Who, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.of(who, now).aloneUntil = now.Add(alone)
}

// Forgive forgets somebody's rudeness.
func (k *Keeper) Forgive(who Who, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.of(who, now)
	s.level, s.silences, s.probes = 0, 0, 0
	s.silentUntil, s.aloneUntil, s.probedUntil = time.Time{}, time.Time{}, time.Time{}
}

// Level is how many times somebody has been rude lately.
func (k *Keeper) Level(who Who, now time.Time) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.of(who, now).level
}

// Heard counts rudeness that the model answered, before it was learned, so that
// the next one is a step further.
func (k *Keeper) Heard(who Who, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.of(who, now)
	s.level, s.rudeAt = s.level+1, now
}
