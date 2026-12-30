package creator

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Named is how an operator knows one bot. Either field may be empty.
type Named struct{ Username, Owner string }

// Title is the bot's @username, or its instance id when that is not known.
func (n Named) Title(id string) string {
	if n.Username == "" {
		return id
	}
	return "@" + strings.TrimPrefix(n.Username, "@")
}

// InstancePrefix starts every instance id creator makes.
const InstancePrefix = "inst:"

// nameFresh is how long a name is used before it is asked again.
const nameFresh = 5 * time.Minute

type cached struct {
	Named
	at time.Time
}

type nameCache struct {
	mu sync.Mutex
	m  map[string]cached
}

// NewClient asks over conn and remembers bot names.
func NewClient(c Client) Client {
	c.names = &nameCache{m: map[string]cached{}}
	return c
}

// Names says who these bots are. It asks creator once for everything it has
// not asked lately; while creator does not answer, what was known is kept, so
// a message's text does not change back and forth. Ids that are not instances
// are ignored.
func (c Client) Names(ctx context.Context, ids []string) map[string]Named {
	out, missing := map[string]Named{}, []string{}
	if c.names != nil {
		c.names.mu.Lock()
		defer c.names.mu.Unlock()
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, InstancePrefix) {
			continue
		}
		var had cached
		if c.names != nil {
			had = c.names.m[id]
		}
		out[id] = had.Named
		if time.Since(had.at) >= nameFresh {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	for batch := range slices.Chunk(slices.Compact(missing), creatorv1.MaxNames) {
		found, err := c.askNames(ctx, batch)
		if err != nil {
			break
		}
		maps.Copy(out, found)
		if c.names != nil {
			for _, id := range batch {
				c.names.m[id] = cached{Named: out[id], at: time.Now()}
			}
		}
	}
	return out
}

func (c Client) askNames(ctx context.Context, ids []string) (map[string]Named, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := natsx.Request[creatorv1.NamesRequest, creatorv1.NamesReply](ctx, c.Conn, creatorv1.SubjInstanceNames,
		creatorv1.NamesRequest{Caller: c.caller(), Instances: ids})
	if err != nil {
		return nil, err
	}
	out := make(map[string]Named, len(res.Items))
	for _, n := range res.Items {
		out[n.Instance] = Named{Username: n.Username, Owner: n.Owner}
	}
	return out, nil
}
