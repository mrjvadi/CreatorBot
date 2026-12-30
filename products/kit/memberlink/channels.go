package memberlink

import (
	"context"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/membership"
)

// Channels lists what the paired ممبرها can check, for the lock picker. A
// ممبر that cannot be asked is named in Unreachable and the rest still show.
func (h *Hub) Channels(ctx context.Context) Listing {
	out := Listing{Enabled: h.Enabled(), Channels: []Channel{}, Unreachable: []string{}}
	type asked struct {
		peer *membership.MemberPeer
		name string
	}
	h.mu.RLock()
	list := make([]asked, 0, len(h.entries))
	for _, e := range h.entries {
		list = append(list, asked{e.peer, e.pair.Username})
	}
	h.mu.RUnlock()
	for _, a := range list {
		chs, err := a.peer.Channels(ctx)
		if err != nil {
			out.Unreachable = append(out.Unreachable, a.name)
			continue
		}
		for _, c := range chs {
			out.Channels = append(out.Channels, Channel{Channel: c, Member: a.name})
		}
	}
	return out
}

// Channel finds one chat among the ممبرها' channels, so a lock can be saved
// on a chat this bot cannot see itself.
func (h *Hub) Channel(ctx context.Context, chat int64) (linkv1.Channel, bool) {
	for _, c := range h.Channels(ctx).Channels {
		if c.ChatID == chat && c.OK {
			return c.Channel, true
		}
	}
	return linkv1.Channel{}, false
}
