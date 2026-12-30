// Package bank is the shared knowledge bank: what was looked up once, with the
// pages it came from, so that it is not searched again while it holds. Nothing
// enters it without a quote that code found in a page that was read, and no
// entry says who asked.
package bank

import "time"

// Kinds of entries.
const (
	KindClaim  = "claim"
	KindHealth = "health"
	KindLaw    = "law"
	KindEvent  = "event"
	KindFact   = "fact"
	// The kinds of answers that change.
	KindNews     = "news"
	KindWeather  = "weather"
	KindSchedule = "schedule"
	KindSport    = "sport"
)

// Verdicts of a claim.
const (
	True     = "true"
	False    = "false"
	Partly   = "partly"
	Unproven = "unproven"
	NotYet   = "not_yet"
	Opinion  = "opinion"
)

// Kinds lists every kind.
func Kinds() []string {
	return []string{KindFact, "person", "place", "company", "product", "software", "howto", KindEvent, KindSport, KindLaw,
		KindHealth, "definition", KindClaim, KindNews, KindWeather, KindSchedule}
}

// Verdicts lists every verdict.
func Verdicts() []string { return []string{True, False, Partly, Unproven, NotYet, Opinion} }

// Source is a page an entry rests on, with the sentence that was quoted.
type Source struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Publisher string `json:"publisher"`
	Date      string `json:"date"`
	Quote     string `json:"quote"`
}

// Old is an earlier answer of an entry.
type Old struct {
	Answer    string    `json:"answer"`
	Verdict   string    `json:"verdict"`
	CheckedAt time.Time `json:"checked_at"`
}

// Entry is one thing the bank knows.
type Entry struct {
	ID          int64
	Kind        string
	Subject     string
	Question    string
	Key         string
	Answer      string
	Lang        string
	Verdict     string
	CorrectText string
	Sources     []Source
	History     []Old
	Confidence  float64
	LearnedAt   time.Time
	CheckedAt   time.Time
	ExpiresAt   time.Time
	ChangedAt   *time.Time
	Hits        int64
	Locked      bool
	// Topic, Keywords and Wordings are what a shared answer is found by, More
	// and Next what its buttons hold. Shown is the answer as it was given, when
	// that is not Answer.
	Topic    string
	Keywords []string
	Wordings []string
	Next     []string
	More     string
	Shown    string
}

// Fresh reports whether the entry still holds. A locked one always does.
func (e Entry) Fresh(now time.Time) bool { return e.Locked || now.Before(e.ExpiresAt) }

const (
	day = 24 * time.Hour
	// maxHistory bounds the earlier answers kept.
	maxHistory = 10
)

// Expiry is how long an entry holds, by its kind and verdict.
func Expiry(kind, verdict string, breaking bool) time.Duration {
	if kind == KindClaim {
		switch {
		case breaking || verdict == NotYet || verdict == Unproven:
			return 6 * time.Hour
		case verdict == Opinion:
			return 180 * day
		}
		return 7 * day
	}
	switch kind {
	case "software":
		return 3 * day
	case KindEvent, "sport":
		return 12 * time.Hour
	case "person", "company", "product":
		return 14 * day
	case KindLaw, KindHealth:
		return 30 * day
	}
	return 180 * day
}

// Update takes a new reading of the same question: the old answer is kept as
// history when the answer or the verdict changed.
func (e Entry) Update(next Entry, now time.Time) Entry {
	next.ID, next.Question, next.Key, next.Lang = e.ID, e.Question, e.Key, e.Lang
	if next.Wordings == nil {
		next.Wordings = e.Wordings
	}
	next.LearnedAt, next.Hits, next.History, next.ChangedAt = e.LearnedAt, e.Hits, e.History, e.ChangedAt
	if next.Verdict != e.Verdict || e.Verdict == "" && Key(next.Answer) != Key(e.Answer) {
		next.History = append([]Old{{Answer: e.Answer, Verdict: e.Verdict, CheckedAt: e.CheckedAt}}, e.History...)
		next.History = next.History[:min(len(next.History), maxHistory)]
		next.ChangedAt = &now
	}
	return next
}
