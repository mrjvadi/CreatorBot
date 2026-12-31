// Package slots decides which campaign sits in which seat of a bot.
//
// Seats come in two kinds. Owned seats exist on free bots only — creator
// says how many (at least one), and the first carries the main sponsor.
// Granted seats are the renter's: as many as the bot said it offers, and
// what fills them earns the renter money. Campaigns are dealt into the
// seats in a fixed order: main into the first owned seat, then the other
// active campaigns by id, rotated by the bot's name so that two bots with
// two seats each do not both show the same two sponsors while the third
// gets nothing. Deterministic, so the same bot asking twice gets the same
// answer and a signed reply can be compared with the last one.
package slots

import (
	"hash/fnv"

	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

// Campaign is what assignment needs to know about one.
type Campaign struct {
	ID      int64
	ChatID  int64
	Title   string
	JoinURL string
	// SharedLink: JoinURL is the campaign's shared link and is shown
	// only after a click intent is issued for it (LAW-ADS-LINK-01).
	SharedLink bool
	Main       bool
	Active     bool
}

// Seat is one filled seat.
type Seat struct {
	Index    int
	Campaign int64
	ChatID   int64
	Kind     string // owned, granted
	Slot     sponsorv1.Slot
}

// Assign deals campaigns into a bot's seats. owned is creator's count (0
// on a paid bot); granted is the renter's. A seat with no campaign left to
// fill it is simply absent: the product shows it as reserved.
func Assign(instance string, owned, granted int, campaigns []Campaign) []Seat {
	var main *Campaign
	var rest []Campaign
	for i := range campaigns {
		c := campaigns[i]
		if !c.Active {
			continue
		}
		// The main sponsor is reserved for an owned seat; a paid bot has
		// none, so there it is a sponsor like any other, dealt first.
		if c.Main && main == nil && owned > 0 {
			main = &campaigns[i]
			continue
		}
		if c.Main {
			rest = append([]Campaign{c}, rest...)
			continue
		}
		rest = append(rest, c)
	}
	// Rotate the pool by the bot's name so sponsors are spread across bots.
	if n := len(rest); n > 1 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(instance))
		k := int(h.Sum32() % uint32(n))
		rest = append(rest[k:], rest[:k]...)
	}
	next := func() (Campaign, bool) {
		if len(rest) == 0 {
			return Campaign{}, false
		}
		c := rest[0]
		rest = rest[1:]
		return c, true
	}

	var out []Seat
	seat := 0
	for i := 0; i < owned; i++ {
		var c Campaign
		ok := false
		if i == 0 && main != nil {
			c, ok = *main, true
		} else {
			c, ok = next()
		}
		if ok {
			out = append(out, Seat{Index: seat, Campaign: c.ID, ChatID: c.ChatID, Kind: "owned", Slot: sponsorv1.Slot{
				ChatID: c.ChatID, JoinURL: c.JoinURL, Title: c.Title, Main: c.Main, PassIfUnverifiable: true,
				CampaignID: c.ID, SharedLink: c.SharedLink,
			}})
		}
		seat++
	}
	for i := 0; i < granted; i++ {
		c, ok := next()
		if ok {
			out = append(out, Seat{Index: seat, Campaign: c.ID, ChatID: c.ChatID, Kind: "granted", Slot: sponsorv1.Slot{
				ChatID: c.ChatID, JoinURL: c.JoinURL, Title: c.Title, Sold: true, PassIfUnverifiable: true,
				CampaignID: c.ID, SharedLink: c.SharedLink,
			}})
		}
		seat++
	}
	return out
}
