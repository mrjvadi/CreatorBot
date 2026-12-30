// Package report turns a chat's stored window into the daily GroupActivity
// event: it merges the day's segments, adds the membership facts, scores them
// and maps the result onto the wire contract.
package report

import (
	"context"
	"math"
	"time"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/groupwatch/internal/features"
	"github.com/mrjvadi/groupwatch/internal/score"
	"github.com/mrjvadi/groupwatch/internal/store"
)

// Window is how many days a report covers, ending with the reported day.
const Window = 7

// Tehran is the calendar the days belong to. Iran has no daylight saving, so a
// fixed offset is exact and needs no tzdata in the image.
func Tehran() *time.Location { return time.FixedZone("Asia/Tehran", 3*3600+1800) }

// DayOf is the Tehran calendar day of t, as YYYY-MM-DD.
func DayOf(t time.Time) string { return t.In(Tehran()).Format(store.DayLayout) }

// Merge adds segment summaries together. Distinct counts are summed, which
// over-counts a token or pair seen in two segments: the score only needs the
// ratio, and over-counting errs on the side of a livelier group, never a harsher one.
func Merge(parts []features.Summary) features.Summary {
	var m features.Summary
	for _, p := range parts {
		m.Messages += p.Messages
		m.Words += p.Words
		m.Useful += p.Useful
		m.Tokens += p.Tokens
		m.DistinctTokens += p.DistinctTokens
		m.Duplicates += p.Duplicates
		m.Links += p.Links
		m.Forwards += p.Forwards
		m.MediaOnly += p.MediaOnly
		m.Replies += p.Replies
		m.ReplyPairs += p.ReplyPairs
		m.RegularSenders = max(m.RegularSenders, p.RegularSenders)
		for h, n := range p.Hours {
			m.Hours[h] += n
		}
	}
	return m
}

// Builder reads a chat's window from the store.
type Builder struct {
	Store *store.Store
	Bot   string // the bot id, a subject token
}

// Build computes the GroupActivity of the 7-day window that ends with day.
func (b Builder) Build(ctx context.Context, chat store.Chat, day string) (publisherv1.GroupActivity, error) {
	end, err := time.ParseInLocation(store.DayLayout, day, Tehran())
	if err != nil {
		return publisherv1.GroupActivity{}, err
	}
	from := end.AddDate(0, 0, -(Window - 1)).Format(store.DayLayout)
	parts, err := b.Store.Segments(ctx, chat.ID, from, day)
	if err != nil {
		return publisherv1.GroupActivity{}, err
	}
	sum := Merge(parts)
	if sum.SenderMessages, err = b.Store.SenderTotals(ctx, chat.ID, from, day); err != nil {
		return publisherv1.GroupActivity{}, err
	}
	facts, err := b.Store.Facts(ctx, chat.ID, from, day, end.AddDate(0, 0, -(Window-1)), end.AddDate(0, 0, 1))
	if err != nil {
		return publisherv1.GroupActivity{}, err
	}
	return Activity(b.Bot, chat, day, sum, facts), nil
}

// Activity scores a merged window and maps it onto the contract. Pure, so a
// test can feed it numbers.
func Activity(bot string, chat store.Chat, day string, sum features.Summary, f store.Facts) publisherv1.GroupActivity {
	r := score.Report{
		Summary: sum, Members: chat.Members, Senders7d: f.Senders7d,
		Bots: f.Bots, Deleted: f.Deleted, Joiners: f.Joiners, NewIDs: f.NewIDs,
		JoinWaves: f.JoinWaves, NeverSpoke: f.NeverSpoke, CrossGroup: f.CrossGroup,
	}
	s := score.Compute(r)
	out := publisherv1.GroupActivity{
		Bot: bot, ChatID: chat.ID, Day: day, Members: chat.Members,
		Messages: sum.Messages, Senders7d: f.Senders7d, UsefulWords: sum.Useful, MessagesWithLinks: sum.Links,
		DuplicateShare: share(sum.Duplicates, sum.Messages),
		ReplyShare:     share(sum.Replies, sum.Messages),
		StickerShare:   share(sum.MediaOnly, sum.Messages),
		ForwardShare:   share(sum.Forwards, sum.Messages),
		SenderGini:     clamp01(score.Gini(sum.SenderMessages)),
		BotShare:       share(f.Bots, chat.Members),
		DeletedShare:   share(f.Deleted, chat.Members),
		SilentJoiners:  share(f.NeverSpoke, f.Joiners),
		Score:          s.Value,
	}
	out.Factors, out.Reasons = factors(s)
	return out
}

// reasonFactor says which factor a score reason belongs to.
func reasonFactor(reason string) string {
	switch reason {
	case score.ReasonLowActiveRatio:
		return score.ActiveRatio
	case score.ReasonFewUsefulWords, score.ReasonLowDiversity, score.ReasonDuplicates, score.ReasonLinkForwardFlood:
		return score.Content
	case score.ReasonNoConversation:
		return score.Conversation
	case score.ReasonFewVoices, score.ReasonFlatHours, score.ReasonFixedIntervals:
		return score.Spread
	case score.ReasonBotMembers, score.ReasonDeletedMembers, score.ReasonNewAccounts, score.ReasonJoinWaves, score.ReasonSilentJoiners:
		return score.Members
	case score.ReasonSharedUsers:
		return score.CrossGroup
	}
	return ""
}

// factors maps the score's factors to the wire, weights as shares summing to 1.
// A day with too little traffic has no factors, only its reason.
func factors(s score.Score) ([]publisherv1.Factor, []string) {
	first := map[string]string{}
	for _, why := range s.Reasons {
		if f := reasonFactor(why); f != "" && first[f] == "" {
			first[f] = why
		}
	}
	var total float64
	for _, w := range score.Weights() {
		total += w.Weight
	}
	out := make([]publisherv1.Factor, 0, len(s.Factors))
	for _, f := range s.Factors {
		out = append(out, publisherv1.Factor{
			Key: f.Factor, Points: int(math.Round(clamp01(f.Sub) * 100)), Weight: f.Weight / total, Reason: first[f.Factor],
		})
	}
	return out, s.Reasons
}

func share(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return clamp01(float64(a) / float64(b))
}

func clamp01(x float64) float64 { return math.Max(0, math.Min(1, x)) }
