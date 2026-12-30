package inbox

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mrjvadi/edge/internal/proxy"
)

// How long after each failed try the next one is; the last repeats.
var delays = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 10 * time.Minute}

const (
	atOnce    = 4           // hosts served at the same time
	spacing   = time.Second // between two sends to one host: its bot limits the rate
	tickEvery = 200 * time.Millisecond
)

// due picks, for every host that may be sent to, its oldest call whose time has
// come, and gives up what is too old.
func (s *store) due(busy map[string]time.Time, limit int) (send, expired []*item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	taken := map[string]bool{}
	for _, it := range s.items {
		if now.Sub(it.received) >= keepFor {
			expired = append(expired, it)
			continue
		}
		if len(send) >= limit || taken[it.host] || now.Before(busy[it.host]) || now.Before(it.next) {
			continue
		}
		taken[it.host] = true
		send = append(send, it)
	}
	return send, expired
}

// wake makes a host's calls due: its bot has just answered.
func (s *store) wake(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		if it.host == host {
			it.next = time.Time{}
		}
	}
}

func (s *store) postpone(it *item, atLeast time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it.tries++
	wait := delays[min(it.tries, len(delays)-1)]
	it.next = s.now().Add(max(wait, min(atLeast, delays[len(delays)-1])))
}

// Run sends what is kept until ctx ends.
func (b *Inbox) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	busy := map[string]time.Time{} // host → not before; far ahead while sending
	done := make(chan string)
	sending := 0
	t := time.NewTicker(b.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// Nothing more is started; what is in flight ends by itself.
			for ; sending > 0; sending-- {
				<-done
			}
			return
		case host := <-done:
			sending--
			busy[host] = b.store.now().Add(b.spacing)
		case <-t.C:
			send, expired := b.store.due(busy, atOnce-sending)
			for _, it := range expired {
				b.log.Warn("a payment call is given up", "host", it.host, "count", 1)
				b.store.remove(it, false)
			}
			for _, it := range send {
				sending++
				busy[it.host] = b.store.now().Add(24 * time.Hour)
				wg.Add(1)
				go func() {
					defer wg.Done()
					b.redeliver(ctx, it)
					done <- it.host
				}()
			}
		}
	}
}

// redeliver sends one kept call, and drops it only on the bot's own definite
// word.
func (b *Inbox) redeliver(ctx context.Context, it *item) {
	c, err := b.store.read(it.name)
	if err != nil {
		b.log.Error("a kept payment call cannot be read", "host", it.host, "count", 1)
		b.store.remove(it, false)
		return
	}
	header := c.Header.Clone()
	if header == nil {
		header = http.Header{}
	}
	header.Set(proxy.HeaderReceived, c.Received.UTC().Format(time.RFC3339))
	res, err := b.send(ctx, c, header)
	switch {
	case err == nil && res.final():
		b.log.Info("a kept payment call is delivered", "host", c.Host, "kind", kindOf(c.URI), "count", 1)
		b.store.remove(it, true)
		b.store.wake(c.Host)
	case err == nil:
		wait, _ := strconv.Atoi(res.header.Get("Retry-After"))
		b.store.postpone(it, time.Duration(wait)*time.Second)
	default:
		b.store.postpone(it, 0)
	}
}

// The bot's answers after which there is nothing to send again.
var definite = []int{400, 401, 403, 404, 410, 413}

func (a answer) final() bool {
	return a.fromBot && (a.status >= 200 && a.status < 400 || slices.Contains(definite, a.status))
}
