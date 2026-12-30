package botbuttons

import (
	"context"
	"log/slog"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
)

// Platform is the Applier of one of the platform's own bots: it follows what
// platformbots answers in switches and tells it what the bot has.
func Platform(set Set, switches *pbot.Client, log *slog.Logger) (*Applier, error) {
	a, err := New(set, switches.Arrangement, Options{Log: log,
		OwnButtons: func(context.Context) bool { return switches.On(pbotv1.KeyOwnButtons) }})
	if err != nil {
		return nil, err
	}
	switches.Declare(a.Declaration())
	return a, nil
}
