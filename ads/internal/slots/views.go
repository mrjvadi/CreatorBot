package slots

import (
	"hash/fnv"

	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

// MaxViewSlots is how many view ads a bot is offered at once. The product
// shows at most one per delivery, the first this user has not seen; the rest
// are fallbacks for a user who has already seen the first.
const MaxViewSlots = 3

// DealViews picks the view ads a bot is offered from the running ones.
// Like Assign, the pool is rotated by the bot's name so bots start at
// different campaigns, and the answer for one bot is stable.
func DealViews(instance string, running []sponsorv1.Slot) []sponsorv1.Slot {
	n := len(running)
	if n == 0 {
		return nil
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(instance))
	k := int(h.Sum32() % uint32(n))
	out := make([]sponsorv1.Slot, 0, min(n, MaxViewSlots))
	for i := 0; i < n && len(out) < MaxViewSlots; i++ {
		out = append(out, running[(k+i)%n])
	}
	return out
}
