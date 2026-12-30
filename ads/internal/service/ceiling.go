package service

import (
	"context"

	"github.com/mrjvadi/ads/internal/store"
)

// payBatch is what one settlement pass owes one bot.
type payBatch struct {
	owner    string
	free     bool
	gross    int64
	members  int
	paid     []store.Paid
	viewPaid []store.ViewPaid
	spends   map[int64]int64

	// A publisher's batch: net is what its owner is paid (the rest of gross is
	// the platform's), lines the audit trail of the members in it.
	pub   bool
	net   int64
	lines []auditLine
}

type auditLine struct {
	campaign, user, chat int64
	minor                int64
	shareBps             int
}

// ceilings is the money a pass may still hand out, shared by joins and views
// so one budget is one ceiling however it is spent.
//
// An advertiser's campaign may pay at most what its budget still holds. The
// platform's own campaigns have no advertiser behind them, so their ceiling
// is whatever the ads account holds beyond advertisers' money (platformRoom):
// the account never goes negative and a platform payout never eats a budget.
type ceilings struct {
	s         *Service
	remaining map[int64]int64
	room      int64
	roomKnown bool
}

// clamp reduces owed to what campaign c can still pay and records it spent.
func (c *ceilings) clamp(ctx context.Context, camp store.Campaign, owed int64) int64 {
	if owed <= 0 {
		return 0
	}
	if camp.Platform() {
		if !c.roomKnown {
			c.room, c.roomKnown = c.s.platformRoom(ctx), true
		}
		owed = min(owed, c.room)
		c.room -= owed
		return owed
	}
	if _, ok := c.remaining[camp.ID]; !ok {
		c.remaining[camp.ID] = camp.Remaining()
	}
	owed = min(owed, c.remaining[camp.ID])
	c.remaining[camp.ID] -= owed
	return owed
}
