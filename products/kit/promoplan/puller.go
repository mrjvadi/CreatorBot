package promoplan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/membership"
)

// ProductPromo is the product slug of the promo bot.
const ProductPromo = "promo"

const (
	// PullEvery is how often each promo bot is asked for its plan.
	PullEvery = time.Minute
	// Validity is how long after a successful pull its plan is still used.
	Validity = 7 * 24 * time.Hour
)

// Config is what a Puller needs; Now, Log and Every may be zero.
type Config struct {
	// Pairs lists the pairings. Required.
	Pairs link.Store
	// Caller asks the paired promo bots over the bus. Nil: the bus is absent,
	// stored plans are still used until they expire.
	Caller membership.Caller
	// Plans is the bot's own copy of the plans. Required.
	Plans Store
	Now   func() time.Time
	Log   *slog.Logger
	Every time.Duration
	// On reports whether ads are switched on; while they are not, nothing is
	// pulled. Nil: always.
	On func(ctx context.Context) bool
}

// Puller keeps the plans of the paired promo bots current.
type Puller struct {
	cfg  Config
	wake chan struct{}

	mu    sync.RWMutex
	plans map[string]Stored // by provider address
}

// New builds a Puller. Run loads the stored plans and starts pulling.
func New(cfg Config) *Puller {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Every <= 0 {
		cfg.Every = PullEvery
	}
	return &Puller{cfg: cfg, wake: make(chan struct{}, 1), plans: map[string]Stored{}}
}

// Load reads the stored plans into memory, so a restart shows the same
// buttons as before it.
func (p *Puller) Load(ctx context.Context) error {
	all, err := p.cfg.Plans.All(ctx)
	if err != nil {
		return fmt.Errorf("promoplan: loading the stored plans: %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.plans = make(map[string]Stored, len(all))
	for _, s := range all {
		p.plans[s.Provider] = s
	}
	return nil
}

// Run loads the stored plans, then pulls at once and every Config.Every (or
// as soon as a pairing changes), until ctx ends.
func (p *Puller) Run(ctx context.Context) {
	if err := p.Load(ctx); err != nil && ctx.Err() == nil {
		p.cfg.Log.Warn("promoplan: starting without the stored plans", "err", err)
	}
	t := time.NewTicker(p.cfg.Every)
	defer t.Stop()
	for {
		p.Sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-t.C:
		}
	}
}

// Sync forgets plans of bots that are no longer paired and of expired plans,
// then pulls every paired promo bot once. A bot that cannot be asked keeps
// its stored plan.
func (p *Puller) Sync(ctx context.Context) {
	if p.cfg.On != nil && !p.cfg.On(ctx) {
		return
	}
	pairs, err := p.cfg.Pairs.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.cfg.Log.Warn("promoplan: reading the pairings", "err", err)
		}
		return
	}
	var providers []string
	for _, pr := range pairs {
		if pr.Product == ProductPromo && pr.Role == link.Consumer && pr.ConnectedAt != nil {
			providers = append(providers, pr.Address)
		}
	}
	p.forget(ctx, providers)
	if p.cfg.Caller == nil {
		return
	}
	for _, addr := range providers {
		if err := p.pull(ctx, addr); err != nil && ctx.Err() == nil {
			p.cfg.Log.Warn("promoplan: pulling a plan", "provider", addr, "err", err)
		}
	}
}

// forget drops the plans of providers not in keep, and expired ones.
func (p *Puller) forget(ctx context.Context, keep []string) {
	now := p.cfg.Now()
	if err := p.cfg.Plans.Retain(ctx, keep); err != nil {
		p.cfg.Log.Warn("promoplan: forgetting unpaired plans", "err", err)
	}
	if err := p.cfg.Plans.DropExpired(ctx, now); err != nil {
		p.cfg.Log.Warn("promoplan: forgetting expired plans", "err", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for addr, s := range p.plans {
		if !contains(keep, addr) || !s.ValidUntil.After(now) {
			delete(p.plans, addr)
		}
	}
}

// drop forgets one provider's plan now.
func (p *Puller) drop(ctx context.Context, provider string) {
	if err := p.cfg.Plans.Delete(ctx, provider); err != nil {
		p.cfg.Log.Warn("promoplan: forgetting an unpaired plan", "provider", provider, "err", err)
	}
	p.mu.Lock()
	delete(p.plans, provider)
	p.mu.Unlock()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// pull asks one promo bot and stores what it says. The provider's valid_until
// is honoured only up to Validity from now, and defaults to it.
func (p *Puller) pull(ctx context.Context, provider string) error {
	have := p.stored(provider)
	var plan linkv1.Plan
	if err := p.cfg.Caller.Call(ctx, provider, linkv1.OpPromoPlan, linkv1.PlanRequest{Rev: have.Rev}, &plan); err != nil {
		return err
	}
	if err := plan.Validate(); err != nil {
		return fmt.Errorf("the plan is invalid: %w", err)
	}
	now := p.cfg.Now()
	until := now.Add(Validity)
	if v := time.UnixMilli(plan.ValidUntil); plan.ValidUntil > 0 && v.Before(until) {
		until = v
	}
	if plan.Unchanged {
		return p.extend(ctx, have, plan.Rev, until, now)
	}
	s := Stored{Provider: provider, Rev: plan.Rev, ValidUntil: until, PulledAt: now, Buttons: plan.Buttons, MaxButtons: plan.MaxButtons}
	if err := p.cfg.Plans.Save(ctx, s); err != nil {
		return err
	}
	p.mu.Lock()
	p.plans[provider] = s
	p.mu.Unlock()
	return nil
}

func (p *Puller) extend(ctx context.Context, have Stored, rev int64, until, now time.Time) error {
	if have.Provider == "" || have.Rev != rev {
		return errors.New("the provider says unchanged at a revision this bot does not hold")
	}
	ok, err := p.cfg.Plans.Extend(ctx, have.Provider, rev, until, now)
	if err != nil || !ok {
		return fmt.Errorf("extending the stored plan (found %v): %w", ok, err)
	}
	have.ValidUntil, have.PulledAt = until, now
	p.mu.Lock()
	p.plans[have.Provider] = have
	p.mu.Unlock()
	return nil
}

func (p *Puller) stored(provider string) Stored {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.plans[provider]
}

// changed asks Run to read the pairings now.
func (p *Puller) changed() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
