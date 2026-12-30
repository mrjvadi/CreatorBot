package memberlink

import (
	"context"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/products/kit/membership"
)

// Checks is what a product asks about its locked chats; *Hub implements it.
type Checks interface {
	Check(ctx context.Context, chat, user int64) membership.Result
	Verifiable(ctx context.Context, chat int64) (ok bool, how string)
	Channel(ctx context.Context, chat int64) (linkv1.Channel, bool)
}

// Switched asks the paired ممبر while its switch is on, and only this bot (Own,
// a Hub without pairings) while it is off.
type Switched struct {
	Paired, Own Checks
	On          func(ctx context.Context) bool
}

func (s Switched) pick(ctx context.Context) Checks {
	if s.On(ctx) {
		return s.Paired
	}
	return s.Own
}

// Check implements membership.Checker.
func (s Switched) Check(ctx context.Context, chat, user int64) membership.Result {
	return s.pick(ctx).Check(ctx, chat, user)
}

// Verifiable says whether chat can be checked now.
func (s Switched) Verifiable(ctx context.Context, chat int64) (bool, string) {
	return s.pick(ctx).Verifiable(ctx, chat)
}

// Channel is the ممبر's entry for chat.
func (s Switched) Channel(ctx context.Context, chat int64) (linkv1.Channel, bool) {
	return s.pick(ctx).Channel(ctx, chat)
}
