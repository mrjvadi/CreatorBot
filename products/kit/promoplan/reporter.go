package promoplan

import (
	"context"
	"errors"
	"sync"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
)

const (
	seenQueue  = 4096             // sightings waiting to be sorted
	seenKept   = 5000             // unsent sightings per promo bot; the oldest go first
	seenTold   = 100_000          // people remembered so they are not sent twice a day
	flushEvery = 5 * time.Second  // how often a batch is sent
	helloEvery = 30 * time.Minute // how often an idle bot says it still reports
	oldPeerFor = time.Hour        // how long an older promo bot is left alone
)

type sighting struct {
	provider string
	seen     Seen
}

type told struct {
	provider     string
	button, user int64
}

// Reporter sends the sightings of a Puller's buttons to the promo bots they
// came from, in batches. Saw never waits: what does not fit is dropped, so a
// report can only undercount. What is queued is lost on a restart.
type Reporter struct {
	p     *Puller
	on    func(context.Context) bool
	queue chan sighting

	// The rest belongs to Run.
	pending map[string][]Seen
	told    map[told]time.Time
	hello   map[string]time.Time
	quiet   map[string]time.Time
	mu      sync.Mutex // Flush may be called beside Run
}

// NewReporter reports for p. While on says no, nothing is sent; nil: always.
func NewReporter(p *Puller, on func(context.Context) bool) *Reporter {
	return &Reporter{p: p, queue: make(chan sighting, seenQueue), pending: map[string][]Seen{},
		told: map[told]time.Time{}, hello: map[string]time.Time{}, quiet: map[string]time.Time{}, on: on}
}

// Saw queues that user was just shown the buttons. A button that is in no
// stored plan (a lock, an expired ad) is ignored. It never blocks.
func (r *Reporter) Saw(user int64, buttons []linkv1.PlanButton) {
	now := r.p.cfg.Now()
	for _, b := range buttons {
		provider := r.p.providerOf(b)
		if provider == "" || user <= 0 {
			continue
		}
		select {
		case r.queue <- sighting{provider, Seen{Button: b.ID, User: user, At: now.UnixMilli()}}:
		default:
		}
	}
}

// providerOf is the promo bot whose plan holds this button. The id is its
// own numbering, so the URL must match too.
func (p *Puller) providerOf(b linkv1.PlanButton) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for addr, s := range p.plans {
		for _, x := range s.Buttons {
			if x.ID == b.ID && x.URL == b.URL {
				return addr
			}
		}
	}
	return ""
}

// Run sorts and sends until ctx ends.
func (r *Reporter) Run(ctx context.Context) {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-r.queue:
			r.mu.Lock()
			r.keep(s)
			r.mu.Unlock()
		case <-t.C:
			r.Flush(ctx)
		}
	}
}

// keep puts a sighting in its provider's batch, once a day per person.
func (r *Reporter) keep(s sighting) {
	k := told{s.provider, s.seen.Button, s.seen.User}
	now := r.p.cfg.Now()
	if at, ok := r.told[k]; ok && now.Sub(at) < 24*time.Hour {
		return
	}
	if len(r.told) >= seenTold {
		clear(r.told) // sending twice changes nothing there
	}
	r.told[k] = now
	r.pending[s.provider] = append(r.pending[s.provider], s.seen)
	if n := len(r.pending[s.provider]); n > seenKept {
		r.pending[s.provider] = r.pending[s.provider][n-seenKept:]
	}
}

// Flush sends what is waiting, and a hello to a promo bot not told anything
// for a while.
func (r *Reporter) Flush(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.queue) > 0 {
		r.keep(<-r.queue)
	}
	if r.p.cfg.Caller == nil || r.on != nil && !r.on(ctx) {
		return
	}
	now := r.p.cfg.Now()
	for _, provider := range r.p.providers() {
		if now.Before(r.quiet[provider]) || len(r.pending[provider]) == 0 && now.Sub(r.hello[provider]) < helloEvery {
			continue
		}
		r.send(ctx, provider)
	}
}

func (r *Reporter) send(ctx context.Context, provider string) {
	q := r.pending[provider]
	n := min(len(q), MaxSeen)
	err := r.p.cfg.Caller.Call(ctx, provider, OpSeen, SeenBody{Items: append([]Seen{}, q[:n]...)}, nil)
	var refused link.ErrRefused
	switch {
	case errors.As(err, &refused) && refused.Code == "unknown_op":
		r.quiet[provider] = r.p.cfg.Now().Add(oldPeerFor)
		delete(r.pending, provider)
	case errors.As(err, &refused) && refused.Code == "feature_off":
		delete(r.pending, provider)
		r.hello[provider] = r.p.cfg.Now()
	case err != nil:
		if ctx.Err() == nil {
			r.p.cfg.Log.Warn("promoplan: reporting sightings", "provider", provider, "err", err)
		}
	default:
		r.pending[provider] = q[n:]
		r.hello[provider] = r.p.cfg.Now()
	}
}

// providers is the promo bots whose plans are held.
func (p *Puller) providers() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]string, 0, len(p.plans))
	for addr := range p.plans {
		out = append(out, addr)
	}
	return out
}
