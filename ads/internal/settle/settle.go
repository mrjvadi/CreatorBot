// Package settle is the arithmetic of paying for a member: no I/O, no
// clock of its own, integer minor units throughout.
//
// A member is worth price × rate × share: the campaign's price per member,
// the bot category's rate (a cinema channel's member is worth more than
// another's), and the share earned by how long they stayed — nothing under
// the first tier, the full price at the top one, steps between. Every
// product of basis points is done in integers and rounded down, so the sum
// of what is paid never exceeds what was earned (SDK-04's cousin: money
// rounds against the platform's obligations, not against the renter, but
// it never rounds up out of nowhere).
//
// Settlement pays the difference between what a member has earned so far
// and what has been paid for them. A stay that grows earns more next time;
// a settlement replayed after a crash finds nothing new and pays nothing.
package settle

import (
	"sort"
	"time"
)

// Tier is one step: at least MinStay of stay earns Share basis points.
type Tier struct {
	MinStay time.Duration
	Share   int // basis points, 0..10000
}

// Policy is the platform's pricing policy.
type Policy struct {
	Tiers []Tier
	Fee   int // basis points
}

// Normalised returns the tiers sorted by stay.
func (p Policy) Normalised() Policy {
	ts := append([]Tier(nil), p.Tiers...)
	sort.Slice(ts, func(i, j int) bool { return ts[i].MinStay < ts[j].MinStay })
	return Policy{Tiers: ts, Fee: p.Fee}
}

// MaxStay is the stay past which nothing more is earned: the top tier's.
func (p Policy) MaxStay() time.Duration {
	var m time.Duration
	for _, t := range p.Tiers {
		if t.MinStay > m {
			m = t.MinStay
		}
	}
	return m
}

// Share is the basis points earned by a stay of d.
func (p Policy) Share(d time.Duration) int {
	share := 0
	for _, t := range p.Tiers {
		if d >= t.MinStay && t.Share > share {
			share = t.Share
		}
	}
	return share
}

// Earned is what a member is worth so far: price × rate × share, rounded
// down at each step so nothing is invented by rounding. The price is per 100
// members, so one member is a hundredth of it.
func Earned(price100 int64, rateBps, shareBps int) int64 {
	if price100 <= 0 || rateBps <= 0 || shareBps <= 0 {
		return 0
	}
	v := price100 * int64(rateBps) / 10000
	return v * int64(shareBps) / 10000 / 100
}

// Owed is what is newly due for a member, never negative: a price or rate
// that was lowered after a payment does not claw anything back.
func Owed(earned, paid int64) int64 {
	if earned <= paid {
		return 0
	}
	return earned - paid
}

// Portion is a share of an amount in basis points, rounded down: what a
// free bot's renter is owed of a member's worth.
func Portion(amount int64, bps int) int64 {
	if amount <= 0 || bps <= 0 {
		return 0
	}
	if bps >= 10000 {
		return amount
	}
	return amount * int64(bps) / 10000
}

// Split takes the fee off a gross payout. Fee rounds down; the renter gets
// the rest, so the two always add up to the gross.
func Split(gross int64, feeBps int) (fee, net int64) {
	if gross <= 0 {
		return 0, 0
	}
	fee = gross * int64(feeBps) / 10000
	return fee, gross - fee
}
