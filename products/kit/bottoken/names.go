package bottoken

import (
	"context"
	"sync"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// namesEvery is how often the usernames are asked for.
const namesEvery = 10 * time.Second

// Names follows the @usernames of the platform bots, so links to them move
// with a switch to another bot. It holds no token.
type Names struct {
	fetch func(context.Context) (pbotv1.NamesReply, error)

	mu    sync.Mutex
	names map[string]string
}

// Names asks for the usernames now and keeps asking until ctx ends. Without a
// bus, or while nobody answers, the environment's names stay.
func (s Service) Names(ctx context.Context) *Names {
	if s.Conn == nil {
		return &Names{}
	}
	n := &Names{fetch: func(ctx context.Context) (pbotv1.NamesReply, error) {
		return natsx.Request[pbotv1.NamesRequest, pbotv1.NamesReply](ctx, s.Conn, pbotv1.SubjNames, pbotv1.NamesRequest{})
	}}
	n.refresh(ctx)
	go n.follow(ctx, namesEvery)
	return n
}

func (n *Names) follow(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.refresh(ctx)
		}
	}
}

// refresh keeps the last answer when there is none.
func (n *Names) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	reply, err := n.fetch(ctx)
	if err != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.names = reply.Names
}

// Live is bot's username as the token service knows it, or "".
func (n *Names) Live(bot string) string {
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.names[bot]
}

// Of gives bot's username as it is now, else env. An empty env means the
// operator wants no link, and stays empty.
func (n *Names) Of(bot, env string) func() string {
	return func() string {
		if live := n.Live(bot); env != "" && live != "" {
			return live
		}
		return env
	}
}

// Read is what name gives now, else static. name may be nil.
func Read(name func() string, static string) string {
	if name != nil {
		if now := name(); now != "" {
			return now
		}
	}
	return static
}
