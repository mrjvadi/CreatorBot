package service_test

import (
	"context"
	"strconv"
	"testing"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// Telegram ids do not fit 32 bits; the operator's filters by owner, by an id
// typed in the search box and by user must take them.
func TestPublisherFiltersTakeIDsBeyond32Bits(t *testing.T) {
	const owner = int64(7_000_000_001)
	r := pubSetup(t)
	ctx := context.Background()
	if err := r.seen(t, 5001, "channel", publisherv1.BotMember, 2000, owner); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]store.ChatFilter{
		"owner":  {Owner: owner},
		"search": {Query: strconv.FormatInt(owner, 10)},
	} {
		list, total, err := r.store.PublisherChats(ctx, f)
		if err != nil || total != 1 || len(list) != 1 {
			t.Errorf("by %s: %d of %d, err %v", name, len(list), total, err)
		}
	}
	if _, err := r.store.RecentJoins(ctx, "", owner, 5); err != nil {
		t.Errorf("recent joins: %v", err)
	}
}
