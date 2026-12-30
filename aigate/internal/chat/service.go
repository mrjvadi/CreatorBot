// Package chat is aigate's service: who may ask, what a call can cost at most,
// the call itself, and what the owner is charged for it.
//
// The order is what keeps money safe. Before anything goes upstream the key is
// claimed together with room in a wallet hold and a place in every limit. The
// answer is handed to the caller first and recorded as charged only after that,
// so a crash in between costs the platform, not the owner, and that cost is in
// the ledger.
package chat

import (
	"context"
	"log/slog"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
)

// Store is the part of the database the service uses.
type Store interface {
	Settings(ctx context.Context) (aiv1.Settings, error)
	Model(ctx context.Context, alias string) (aiv1.Model, error)
	Models(ctx context.Context) ([]aiv1.Model, error)
	Instance(ctx context.Context, id string) (store.Instance, error)
	SetInstance(ctx context.Context, id string, v store.Instance, actor string) error
	Lookup(ctx context.Context, instance, key string) (store.Request, error)
	Claim(ctx context.Context, c store.Claim) error
	Settle(ctx context.Context, v store.Settlement) (int64, error)
	StalePending(ctx context.Context, before time.Time) ([]store.Request, error)
	Prune(ctx context.Context, before time.Time) error
	Mismatches(ctx context.Context) (int64, error)
	InstanceUse(ctx context.Context, instance, payer string, since time.Time) (store.Use, error)
	PayerDay(ctx context.Context, payer string, at time.Time) (int64, error)
	HasOpenHold(ctx context.Context, payer string) (bool, error)
}

// Creator says who owns a bot.
type Creator interface {
	Instance(ctx context.Context, id, user string) (platform.Instance, error)
}

// Balances reads a payer's balance.
type Balances interface {
	Balance(ctx context.Context, payer string) (int64, error)
}

// Keeper opens and settles the shared holds.
type Keeper interface {
	Open(ctx context.Context, payer string, need int64) error
	Sweep(ctx context.Context) error
}

// Model calls the upstream providers.
type Model interface {
	Complete(ctx context.Context, call upstream.Call) (upstream.Answer, error)
}

// Deps is what the service is built from.
type Deps struct {
	Store    Store
	Creator  Creator
	Balances Balances
	Keeper   Keeper
	Upstream Model
	// HoldAge is how long a hold takes new calls.
	HoldAge time.Duration
	Now     func() time.Time
	Log     *slog.Logger
}

// Service answers the contract's requests.
type Service struct {
	Deps
	answers *cache
	opening stripes
}

// New builds the service.
func New(d Deps) *Service { return &Service{Deps: d, answers: newCache(d.Now)} }
