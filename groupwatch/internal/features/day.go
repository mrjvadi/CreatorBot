package features

import (
	"math"
	"sort"
)

// Summary is one group's day, reduced to numbers. It is the part of the daily
// report that comes from messages; membership facts are added by the caller.
type Summary struct {
	Messages       int
	SenderMessages []int // messages per distinct sender, unordered
	Hours          [24]int
	Words, Useful  int
	Tokens         int // useful tokens seen (with repeats)
	DistinctTokens int
	Duplicates     int // messages whose text hash was already seen
	Links          int
	Forwards       int
	MediaOnly      int
	Replies        int // replies to another user
	ReplyPairs     int // distinct (sender, replied-to) pairs
	RegularSenders int // senders with >= MinRegular messages at near-fixed intervals
}

// Fixed-interval detection: a sender with this many messages whose gaps vary
// by less than RegularCV (stddev/mean) is a timer, not a person.
const (
	MinRegular = 6
	RegularCV  = 0.1

	maxDistinctTokens = 200_000
	maxPairs          = 100_000
)

// Day accumulates Features for one group and day, in memory.
type Day struct {
	s       Summary
	senders map[int64][]int64 // sender -> message times (unix seconds)
	hashes  map[uint64]struct{}
	tokens  map[uint64]struct{}
	pairs   map[[2]int64]struct{}
	nTokens int
}

// NewDay returns an empty accumulator. seenHashes are the text hashes kept
// from the previous 48 hours, so a repeat across midnight still counts.
func NewDay(seenHashes []uint64) *Day {
	d := &Day{
		senders: map[int64][]int64{},
		hashes:  make(map[uint64]struct{}, len(seenHashes)),
		tokens:  map[uint64]struct{}{},
		pairs:   map[[2]int64]struct{}{},
	}
	for _, h := range seenHashes {
		d.hashes[h] = struct{}{}
	}
	return d
}

// Add folds one message in.
func (d *Day) Add(f Feature) {
	d.s.Messages++
	d.senders[f.Sender] = append(d.senders[f.Sender], f.At.Unix())
	d.s.Hours[f.At.Hour()]++
	d.s.Words += f.Words
	d.s.Useful += f.Useful
	if f.HasLink {
		d.s.Links++
	}
	if f.IsForward {
		d.s.Forwards++
	}
	if f.MediaOnly {
		d.s.MediaOnly++
	}
	if f.ReplyToUser != 0 && f.ReplyToUser != f.Sender {
		d.s.Replies++
		if len(d.pairs) < maxPairs {
			d.pairs[[2]int64{f.Sender, f.ReplyToUser}] = struct{}{}
		}
	}
	for _, h := range f.TokenHashes {
		d.nTokens++
		if len(d.tokens) < maxDistinctTokens {
			d.tokens[h] = struct{}{}
		}
	}
	if f.TextHash != 0 {
		if _, dup := d.hashes[f.TextHash]; dup && f.Words >= MinDupWords {
			d.s.Duplicates++
		}
		d.hashes[f.TextHash] = struct{}{}
	}
}

// SeenHashes returns the text hashes to keep for the next 48 hours.
func (d *Day) SeenHashes() []uint64 {
	out := make([]uint64, 0, len(d.hashes))
	for h := range d.hashes {
		out = append(out, h)
	}
	return out
}

// Summary closes the day.
func (d *Day) Summary() Summary {
	s := d.s
	s.Tokens = d.nTokens
	s.DistinctTokens = len(d.tokens)
	s.ReplyPairs = len(d.pairs)
	for _, times := range d.senders {
		s.SenderMessages = append(s.SenderMessages, len(times))
		if isRegular(times) {
			s.RegularSenders++
		}
	}
	return s
}

func isRegular(times []int64) bool {
	if len(times) < MinRegular {
		return false
	}
	ts := append([]int64(nil), times...)
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	gaps := make([]float64, 0, len(ts)-1)
	var sum float64
	for i := 1; i < len(ts); i++ {
		g := float64(ts[i] - ts[i-1])
		gaps = append(gaps, g)
		sum += g
	}
	mean := sum / float64(len(gaps))
	if mean < 1 {
		return false
	}
	var v float64
	for _, g := range gaps {
		v += (g - mean) * (g - mean)
	}
	return math.Sqrt(v/float64(len(gaps)))/mean < RegularCV
}
