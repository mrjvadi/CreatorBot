// Package score turns one group's daily report into a number 0..100 and the
// reasons for it, in the same spirit as ads/internal/trust: no black box, every
// point lost has a key the hub can translate, and a group with too little
// data gets a neutral score instead of a guess.
package score

import (
	"math"
	"sort"

	"github.com/mrjvadi/groupwatch/internal/features"
)

// Report is the daily per-group report: the message Summary plus the
// membership facts the service counts from Bot API calls.
type Report struct {
	features.Summary

	Members   int // member count sampled today
	Senders7d int // distinct senders over the last 7 days

	Bots       int // members known to be bots
	Deleted    int // deleted accounts
	Joiners    int // joined in the window
	NewIDs     int // of those, accounts with very recent ids
	JoinWaves  int // bursts of joins inside a short bucket
	NeverSpoke int // of the joiners, never sent a message

	CrossGroup int // senders seen speaking in many of our groups
}

// Factors, in report order. Keys double as the first part of reason keys.
const (
	ActiveRatio  = "active_ratio"
	Content      = "content"
	Conversation = "conversation"
	Spread       = "spread"
	Members      = "members"
	CrossGroup   = "cross_group"
)

// Weights is the ONE table of factor weights; they sum to 100.
func Weights() []FactorWeight {
	return []FactorWeight{
		{ActiveRatio, 25},
		{Content, 20},
		{Conversation, 15},
		{Spread, 15},
		{Members, 15},
		{CrossGroup, 10},
	}
}

// FactorWeight is one row of the weight table.
type FactorWeight struct {
	Factor string
	Weight float64
}

// Reason keys; the hub translates them.
const (
	ReasonFewMessages      = "few_messages"       // not enough traffic to judge
	ReasonLowActiveRatio   = "low_active_ratio"   // few of the members talk
	ReasonFewUsefulWords   = "few_useful_words"   // messages carry little content
	ReasonLowDiversity     = "low_diversity"      // the same few words again and again
	ReasonDuplicates       = "duplicates"         // repeated messages
	ReasonLinkForwardFlood = "link_forward_flood" // links, forwards, stickers dominate
	ReasonNoConversation   = "no_conversation"    // nobody replies to anybody
	ReasonFewVoices        = "few_voices"         // a handful of senders write it all
	ReasonFlatHours        = "flat_hours"         // same activity at 4am as at 8pm
	ReasonFixedIntervals   = "fixed_intervals"    // senders post on a timer
	ReasonBotMembers       = "bot_members"
	ReasonDeletedMembers   = "deleted_members"
	ReasonNewAccounts      = "new_accounts"
	ReasonJoinWaves        = "join_waves"
	ReasonSilentJoiners    = "silent_joiners"
	ReasonSharedUsers      = "shared_users" // the same users fill many of our groups
)

// Labels, shared with ads/internal/trust.
const (
	Trusted    = "trusted"    // >= 70
	Normal     = "normal"     // >= 40
	Suspicious = "suspicious" // >= 20
	HighRisk   = "high_risk"  // < 20
)

// Tunables.
const (
	NeutralScore = 60
	MinMessages  = 50 // below this the day says too little
	MinHourMsgs  = 100
	subReason    = 0.5 // a sub-score below this puts its reasons in the output
)

// FactorScore is one factor's outcome.
type FactorScore struct {
	Factor string
	Sub    float64 // 0..1
	Weight float64
	Points float64 // Sub * Weight
}

// Score is the verdict: Value 0..100, a label, the reasons and the factors.
type Score struct {
	Value   int
	Label   string
	Reasons []string
	Factors []FactorScore
}

// Compute scores a daily report.
func Compute(r Report) Score {
	if r.Messages < MinMessages || r.Members <= 0 {
		return Score{Value: NeutralScore, Label: LabelOf(NeutralScore), Reasons: []string{ReasonFewMessages}}
	}
	subs := map[string]float64{}
	var reasons []string
	for factor, fn := range map[string]func(Report) (float64, []string){
		ActiveRatio: activeRatio, Content: content, Conversation: conversation,
		Spread: spread, Members: members, CrossGroup: crossGroup,
	} {
		sub, why := fn(r)
		subs[factor] = sub
		if sub < subReason || len(why) > 0 && (factor == Content || factor == Spread || factor == Members) {
			reasons = append(reasons, why...)
		}
	}
	var total float64
	out := Score{}
	for _, w := range Weights() {
		fs := FactorScore{Factor: w.Factor, Sub: subs[w.Factor], Weight: w.Weight}
		fs.Points = fs.Sub * w.Weight
		total += fs.Points
		out.Factors = append(out.Factors, fs)
	}
	out.Value = int(math.Round(total))
	out.Label = LabelOf(out.Value)
	sort.Strings(reasons)
	out.Reasons = reasons
	return out
}

// LabelOf maps a value to its label.
func LabelOf(v int) string {
	switch {
	case v >= 70:
		return Trusted
	case v >= 40:
		return Normal
	case v >= 20:
		return Suspicious
	}
	return HighRisk
}

func clamp(x float64) float64 { return math.Max(0, math.Min(1, x)) }

func ratio(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// activeRatio: distinct senders over 7 days against the member count. A
// group where 10% talk is fully healthy; 1% is a crowd that does not speak.
func activeRatio(r Report) (float64, []string) {
	sub := clamp(ratio(r.Senders7d, r.Members) / 0.10)
	return sub, []string{ReasonLowActiveRatio}
}

func content(r Report) (float64, []string) {
	var why []string
	useful := clamp(ratio(r.Useful, r.Messages) / 4)
	diversity := 1.0
	if r.Tokens >= 30 {
		diversity = clamp(ratio(r.DistinctTokens, r.Tokens) / 0.4)
	}
	dup := 1 - clamp(ratio(r.Duplicates, r.Messages)/0.3)
	junk := 1 - clamp(ratio(r.Links+r.Forwards+r.MediaOnly, r.Messages)/0.6)
	if useful < subReason {
		why = append(why, ReasonFewUsefulWords)
	}
	if diversity < subReason {
		why = append(why, ReasonLowDiversity)
	}
	if dup < subReason {
		why = append(why, ReasonDuplicates)
	}
	if junk < subReason {
		why = append(why, ReasonLinkForwardFlood)
	}
	return 0.3*useful + 0.2*diversity + 0.25*dup + 0.25*junk, why
}

func conversation(r Report) (float64, []string) {
	share := clamp(ratio(r.Replies, r.Messages) / 0.15)
	pairs := clamp(ratio(r.ReplyPairs, len(r.SenderMessages)) / 0.5)
	return 0.6*share + 0.4*pairs, []string{ReasonNoConversation}
}

func spread(r Report) (float64, []string) {
	var why []string
	g := 1 - clamp((gini(r.SenderMessages)-0.7)/0.25)
	hours := 1.0
	if r.Messages >= MinHourMsgs {
		hours = 1 - clamp((hourEntropy(r.Hours)-0.93)/0.06)
	}
	regular := 1 - clamp(ratio(r.RegularSenders, len(r.SenderMessages))/0.5)
	if g < subReason {
		why = append(why, ReasonFewVoices)
	}
	if hours < subReason {
		why = append(why, ReasonFlatHours)
	}
	if regular < subReason {
		why = append(why, ReasonFixedIntervals)
	}
	return 0.35*g + 0.35*hours + 0.3*regular, why
}

func members(r Report) (float64, []string) {
	bots := clamp(ratio(r.Bots, r.Members) / 0.05)
	del := clamp(ratio(r.Deleted, r.Members) / 0.10)
	var newIDs, never float64
	if r.Joiners >= 10 {
		newIDs = clamp(ratio(r.NewIDs, r.Joiners) / 0.5)
		never = clamp((ratio(r.NeverSpoke, r.Joiners) - 0.5) / 0.4)
	}
	waves := clamp(float64(r.JoinWaves) / 3)
	pen := 0.25*bots + 0.2*del + 0.2*newIDs + 0.15*waves + 0.2*never
	var why []string
	for _, c := range []struct {
		p   float64
		key string
	}{{bots, ReasonBotMembers}, {del, ReasonDeletedMembers}, {newIDs, ReasonNewAccounts},
		{waves, ReasonJoinWaves}, {never, ReasonSilentJoiners}} {
		if c.p >= subReason {
			why = append(why, c.key)
		}
	}
	return 1 - pen, why
}

func crossGroup(r Report) (float64, []string) {
	share := ratio(r.CrossGroup, r.Senders7d)
	return 1 - clamp((share-0.1)/0.4), []string{ReasonSharedUsers}
}

// gini of messages per sender: 0 = everyone writes the same, 1 = one writes all.
func gini(counts []int) float64 {
	n := len(counts)
	if n < 2 {
		return 1
	}
	xs := append([]int(nil), counts...)
	sort.Ints(xs)
	var cum, total float64
	for i, x := range xs {
		cum += float64(i+1) * float64(x)
		total += float64(x)
	}
	if total == 0 {
		return 0
	}
	return (2*cum)/(float64(n)*total) - float64(n+1)/float64(n)
}

// hourEntropy is the Shannon entropy of the 24-hour profile over ln 24:
// 1.0 is perfectly flat, people sit well below.
func hourEntropy(h [24]int) float64 {
	var total float64
	for _, c := range h {
		total += float64(c)
	}
	if total == 0 {
		return 0
	}
	var e float64
	for _, c := range h {
		if c == 0 {
			continue
		}
		p := float64(c) / total
		e -= p * math.Log(p)
	}
	return e / math.Log(24)
}

// Gini is the inequality of messages per sender, for the daily report's
// sender_gini field (0 = even, 1 = one sender writes everything).
func Gini(counts []int) float64 { return gini(counts) }
