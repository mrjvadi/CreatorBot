package trust

import (
	"math"
	"sort"
	"time"
)

// Platform-wide verification (spec PUBLISHERS-SPEC §1). One scorer for every
// traffic source — a bot's join wall, a publisher's channel or group — and for
// every user. Timing signals are common to all; a channel adds its member-count
// trend, a group adds the group watcher's activity score. Everything here is a
// pure function: the service gathers observations, this decides.

// Source kinds.
const (
	KindBot     = "bot"
	KindChannel = "channel"
	KindGroup   = "group"
)

// Reasons added by the platform-wide scorer, with those of trust.go and views.go.
const (
	ReasonInstantClicks = "instant_clicks" // joined within seconds of the link appearing
	ReasonFixedDelay    = "fixed_delay"    // the same user always reacts after the same time
	ReasonSameHour      = "same_hour"      // the same user always joins at the same hour
	ReasonThinAccounts  = "thin_accounts"  // bots, or accounts without a name or premium
	ReasonCountSpikes   = "count_spikes"   // member count jumps after a post, then falls back
	ReasonLowReach      = "low_reach"      // a post reaches a tiny share of the members
	ReasonLowActivity   = "low_activity"   // a group that talks little or in a pattern
	ReasonBanned        = "banned"         // the operator banned the user
)

// Timing thresholds.
const (
	InstantSeconds     = 5    // a join closer than this to the link is a reflex, not a reader
	FixedDelayCV       = 0.15 // humans vary: a coefficient of variation under this is a timer
	FixedDelayMinJoins = 4
	SameHourShare      = 0.8
	SameHourMinJoins   = 5
	LowReachShare      = 0.02 // views per member under this is a dead audience
)

// Quality multiplier (spec §1.5).
const (
	SmoothFactor     = 0.3 // daily: q moves this far toward its target
	FullQualityScore = 70  // at or above, the target is 1
	ZeroQualityScore = 20  // at or below, the target is 0
	StartQChannel    = 1.0
	StartQGroup      = 0.8
	StartQBot        = 1.0
)

// Reason is one thing that cost a source or user points.
type Reason struct {
	Key    string
	Value  float64
	Points int
}

// Obs is one join as the timing signals see it.
type Obs struct {
	User      int64
	PostedAt  time.Time // when the link was shown; zero when unknown
	ClickedAt time.Time // when the person joined
	Thin      bool
}

// Delay is the reaction time, when both ends are known.
func (o Obs) Delay() (time.Duration, bool) {
	if o.PostedAt.IsZero() || o.ClickedAt.IsZero() || o.ClickedAt.Before(o.PostedAt) {
		return 0, false
	}
	return o.ClickedAt.Sub(o.PostedAt), true
}

// UserFlags is what one person's joins say about them.
type UserFlags struct {
	Joins      int
	Timed      int // joins with a known reaction delay
	Instant    int // of those, under InstantSeconds
	FixedDelay bool
	SameHour   bool
	Thin       int
}

// Flags reads one person's joins, anywhere on the platform.
func Flags(obs []Obs) UserFlags {
	f := UserFlags{Joins: len(obs)}
	var delays []float64
	hours := map[int]int{}
	clicked := 0
	for _, o := range obs {
		if o.Thin {
			f.Thin++
		}
		if !o.ClickedAt.IsZero() {
			hours[o.ClickedAt.UTC().Hour()]++
			clicked++
		}
		if d, ok := o.Delay(); ok {
			f.Timed++
			delays = append(delays, d.Seconds())
			if d < InstantSeconds*time.Second {
				f.Instant++
			}
		}
	}
	if len(delays) >= FixedDelayMinJoins {
		f.FixedDelay = coefficientOfVariation(delays) < FixedDelayCV
	}
	if clicked >= SameHourMinJoins {
		most := 0
		for _, n := range hours {
			most = max(most, n)
		}
		f.SameHour = float64(most)/float64(clicked) >= SameHourShare
	}
	return f
}

func coefficientOfVariation(xs []float64) float64 {
	var sum float64
	for _, x := range xs {
		sum += x
	}
	mean := sum / float64(len(xs))
	if mean <= 0 {
		return 0 // everything at once: as machine-like as it gets
	}
	var sq float64
	for _, x := range xs {
		sq += (x - mean) * (x - mean)
	}
	return math.Sqrt(sq/float64(len(xs))) / mean
}

// Sample is one member-count reading of a channel.
type Sample struct {
	At      time.Time
	Members int
}

// CountSpikes counts jumps in a member count that fall back within a few
// samples: people brought in for a post and gone again. A jump is a rise of
// at least max(50, 5%) of the count; it is a spike when, within the next
// spikeLookahead samples, the count returns to within 40% of the rise.
func CountSpikes(samples []Sample) int {
	const spikeLookahead = 6
	s := append([]Sample(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i].At.Before(s[j].At) })
	spikes := 0
	for i := 1; i < len(s); i++ {
		base := s[i-1].Members
		rise := s[i].Members - base
		if rise < max(50, base/20) {
			continue
		}
		for j := i + 1; j < len(s) && j <= i+spikeLookahead; j++ {
			if float64(s[j].Members) <= float64(base)+0.4*float64(rise) {
				spikes++
				i = j
				break
			}
		}
	}
	return spikes
}

// Input is everything the scorer reads about one source.
type Input struct {
	Kind  string
	Stats Stats
	// Joins are the source's joins in the window; ByUser holds each of those
	// people's joins anywhere (including these).
	Joins  []Obs
	ByUser map[int64][]Obs
	// Samples are a channel's member counts; Activity is a group's report
	// score, -1 when there is none; Reach is views per member, -1 unknown.
	Samples  []Sample
	Activity int
	Reach    float64
}

// Result is a source's score and why.
type Result struct {
	Score   int
	Label   string
	Reasons []Reason
	// Judged is false when there was too little to judge: the score is
	// neutral and must not move q.
	Judged bool
}

// Assess scores one source. The base is trust.Score over the join stats; the
// timing signals, the account mix and the kind's extras take points off it.
func Assess(in Input) Result {
	base, keys := Score(in.Stats)
	acc := accumulator{score: base, reasons: baseReasons(in.Stats, keys)}
	flags := make(map[int64]UserFlags, len(in.ByUser))
	for u, obs := range in.ByUser {
		flags[u] = Flags(obs)
	}
	timed := acc.timing(in.Joins, flags)
	acc.accounts(in.Joins, flags)
	switch in.Kind {
	case KindChannel:
		acc.channelExtras(in)
	case KindGroup:
		acc.groupExtras(in, in.Stats.Joins >= MinJoins || timed)
	}
	return acc.result(in, timed)
}

// accumulator is a score being worn down by reasons.
type accumulator struct {
	score   int
	reasons []Reason
}

func (a *accumulator) take(key string, value float64, points int) {
	if points <= 0 {
		return
	}
	a.score -= points
	a.reasons = append(a.reasons, Reason{Key: key, Value: value, Points: points})
}

// penalty takes points when a share passes its threshold: share×scale, at most limit.
func (a *accumulator) penalty(key string, share, threshold, scale float64, limit int) {
	if share > threshold {
		a.take(key, share, min(limit, int(math.Round(share*scale))))
	}
}

// timing applies the reaction-time signals and reports whether there were
// enough timed joins to judge by them.
func (a *accumulator) timing(joins []Obs, flags map[int64]UserFlags) bool {
	var timed, instant, fixed int
	for _, o := range joins {
		d, ok := o.Delay()
		if !ok {
			continue
		}
		timed++
		if d < InstantSeconds*time.Second {
			instant++
		}
		if flags[o.User].FixedDelay {
			fixed++
		}
	}
	if timed < MinJoins {
		return false
	}
	a.penalty(ReasonInstantClicks, float64(instant)/float64(timed), 0.10, 80, 60)
	a.penalty(ReasonFixedDelay, float64(fixed)/float64(timed), 0.10, 40, 30)
	return true
}

// accounts applies the signals about who the joiners are.
func (a *accumulator) accounts(joins []Obs, flags map[int64]UserFlags) {
	if len(joins) < MinJoins {
		return
	}
	sameHour, thin := 0, 0
	for _, o := range joins {
		if flags[o.User].SameHour {
			sameHour++
		}
		if o.Thin {
			thin++
		}
	}
	n := float64(len(joins))
	a.penalty(ReasonSameHour, float64(sameHour)/n, 0.20, 30, 20)
	a.penalty(ReasonThinAccounts, float64(thin)/n, 0.30, 20, 15)
}

func (a *accumulator) channelExtras(in Input) {
	if spikes := CountSpikes(in.Samples); spikes > 0 {
		a.take(ReasonCountSpikes, float64(spikes), min(20, spikes*5))
	}
	if in.Reach >= 0 && in.Reach < LowReachShare {
		a.take(ReasonLowReach, in.Reach, 15)
	}
}

func (a *accumulator) groupExtras(in Input, joinKnown bool) {
	if in.Activity < 0 {
		return
	}
	a.blendActivity(joinKnown, in.Activity)
}

func (a *accumulator) result(in Input, timed bool) Result {
	judged := in.Stats.Joins >= MinJoins || timed || in.Stats.Views >= MinViews || (in.Kind == KindGroup && in.Activity >= 0)
	score := a.score
	if !judged {
		score = Neutral
	}
	score = min(100, max(0, score))
	sort.SliceStable(a.reasons, func(i, j int) bool {
		if a.reasons[i].Points != a.reasons[j].Points {
			return a.reasons[i].Points > a.reasons[j].Points
		}
		return a.reasons[i].Key < a.reasons[j].Key
	})
	return Result{Score: score, Label: Label(score), Reasons: a.reasons, Judged: judged}
}

// activityJoinWeight is the share the join record keeps when a group's
// activity report is also known.
const activityJoinWeight = 0.6

func (a *accumulator) blendActivity(joinKnown bool, activity int) {
	if !joinKnown {
		if activity < FullQualityScore {
			a.reasons = append(a.reasons, Reason{Key: ReasonLowActivity, Value: float64(activity), Points: 100 - activity})
		}
		a.score = activity
		return
	}
	blended := int(math.Round(activityJoinWeight*float64(a.score) + (1-activityJoinWeight)*float64(activity)))
	if lost := a.score - blended; lost > 0 {
		a.reasons = append(a.reasons, Reason{Key: ReasonLowActivity, Value: float64(activity), Points: lost})
	}
	a.score = blended
}

// baseReasons gives the keys Score returned their measured value and the
// points their factor lost.
func baseReasons(s Stats, keys []string) []Reason {
	out := make([]Reason, 0, len(keys))
	if s.Joins == 0 {
		for _, k := range keys {
			out = append(out, Reason{Key: k})
		}
		return out
	}
	joins := float64(s.Joins)
	for _, k := range keys {
		switch k {
		case ReasonLowRetention:
			kept := 1 - float64(s.UnderDay)/joins
			out = append(out, Reason{Key: k, Value: 1 - kept, Points: 35 - int(35*kept)})
		case ReasonShortStays:
			r := float64(s.Short) / joins
			out = append(out, Reason{Key: k, Value: r, Points: 25 - steps(r, []step{{0.05, 25}, {0.15, 18}, {0.30, 10}, {0.50, 4}})})
		case ReasonMassJoin:
			r := float64(s.MaxBurst) / joins
			out = append(out, Reason{Key: k, Value: r, Points: 20 - steps(r, []step{{0.10, 20}, {0.25, 14}, {0.50, 6}})})
		case ReasonFarmUsers:
			r := float64(s.Farmers) / joins
			out = append(out, Reason{Key: k, Value: r, Points: 20 - steps(r, []step{{0, 20}, {0.05, 14}, {0.20, 6}})})
		default:
			out = append(out, Reason{Key: k})
		}
	}
	return out
}

// Blocked reports whether a label means no payout and no new posts: suspicious or worse.
func Blocked(label string) bool { return label == Suspicious || label == HighRisk }

// Target is the quality a score deserves: 1 from FullQualityScore up, 0 from
// ZeroQualityScore down, a straight line between.
func Target(score int) float64 {
	switch {
	case score >= FullQualityScore:
		return 1
	case score <= ZeroQualityScore:
		return 0
	}
	return float64(score-ZeroQualityScore) / float64(FullQualityScore-ZeroQualityScore)
}

// NextQ is one day's move of q toward the target of today's score. Four
// decimals: q is shown and compared, never accumulated float noise.
func NextQ(old float64, score int) float64 {
	q := old + SmoothFactor*(Target(score)-old)
	return math.Round(min(1, max(0, q))*10000) / 10000
}

// StartQ is the quality a source starts with.
func StartQ(kind string) float64 {
	if kind == KindGroup {
		return StartQGroup
	}
	return StartQChannel
}

// UserInput is what the user score reads.
type UserInput struct {
	Obs        []Obs
	ShortStays int // times they left a chat within ShortStaySeconds, anywhere
	Banned     bool
}

// UserScore rates one Telegram user platform-wide, 0..100, and says why.
func UserScore(in UserInput) (int, []Reason) {
	if in.Banned {
		return 0, []Reason{{Key: ReasonBanned, Value: 1, Points: 100}}
	}
	f := Flags(in.Obs)
	acc := accumulator{score: 100}
	if in.ShortStays >= FarmThreshold {
		acc.take(ReasonFarmUsers, float64(in.ShortStays), 40)
	}
	if f.FixedDelay {
		acc.take(ReasonFixedDelay, 1, 35)
	}
	if f.SameHour {
		acc.take(ReasonSameHour, 1, 25)
	}
	if f.Timed >= 3 && float64(f.Instant)/float64(f.Timed) >= 0.5 {
		acc.take(ReasonInstantClicks, float64(f.Instant)/float64(f.Timed), 35)
	}
	if f.Joins >= 3 && float64(f.Thin)/float64(f.Joins) >= 0.8 {
		acc.take(ReasonThinAccounts, float64(f.Thin)/float64(f.Joins), 10)
	}
	return max(0, acc.score), acc.reasons
}
