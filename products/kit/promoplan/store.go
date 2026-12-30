// Package promoplan keeps a bot's copy of the ad plans of its paired promo
// bots. A Puller asks each promo bot for its plan every minute and stores it
// in the bot's own database; Active then answers "which ad buttons show now"
// from memory, so a promo bot that is down changes nothing until the plan's
// valid_until, and an ad stays off the moment its pairing is removed.
//
// Ad buttons are decoration: every failure here fails open (no ad buttons),
// never blocks the bot's own job.
package promoplan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Stored is the last plan of one promo bot.
type Stored struct {
	Provider   string // the promo bot's link address
	Rev        int64
	ValidUntil time.Time
	PulledAt   time.Time
	Buttons    []linkv1.PlanButton
	// MaxButtons is the promo bot's cap on this plan's buttons (0: none).
	MaxButtons int
}

// body is how a plan sits in the plan column: the cap travels with the
// buttons, so no schema change is needed.
type body struct {
	Buttons    []linkv1.PlanButton `json:"buttons"`
	MaxButtons int                 `json:"max_buttons,omitempty"`
}

// decodeBody reads the column; a bare array is a plan stored before the cap
// existed.
func decodeBody(raw []byte) (body, error) {
	var b body
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '[' {
		return b, json.Unmarshal(t, &b.Buttons)
	}
	return b, json.Unmarshal(raw, &b)
}

// Store keeps the plans of one bot instance.
type Store interface {
	// All is every stored plan.
	All(ctx context.Context) ([]Stored, error)
	// Save replaces the plan of s.Provider.
	Save(ctx context.Context, s Stored) error
	// Extend moves valid_until and pulled_at of the plan the provider has at
	// rev; false when no plan at that rev is stored.
	Extend(ctx context.Context, provider string, rev int64, validUntil, pulledAt time.Time) (bool, error)
	// Delete forgets one provider's plan.
	Delete(ctx context.Context, provider string) error
	// Retain forgets every plan whose provider is not listed.
	Retain(ctx context.Context, providers []string) error
	// DropExpired forgets the plans whose valid_until is not after now.
	DropExpired(ctx context.Context, now time.Time) error
}

// PGStore is the Store on promo_plans (schema.sql). The pool must be opened as
// the instance (pgstore.Open): nothing here filters on it.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore keeps plans in pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

var _ Store = (*PGStore)(nil)

// All implements Store.
func (s *PGStore) All(ctx context.Context) ([]Stored, error) {
	rows, err := s.pool.Query(ctx, `select provider, rev, valid_until, pulled_at, plan from promo_plans order by provider`)
	if err != nil {
		return nil, pgstore.Wrap("promo plans", err)
	}
	defer rows.Close()
	var out []Stored
	for rows.Next() {
		var p Stored
		var raw []byte
		if err := rows.Scan(&p.Provider, &p.Rev, &p.ValidUntil, &p.PulledAt, &raw); err != nil {
			return nil, pgstore.Wrap("promo plans", err)
		}
		b, err := decodeBody(raw)
		if err != nil {
			return nil, fmt.Errorf("promoplan: the stored plan of %s is unreadable: %w", p.Provider, err)
		}
		p.Buttons, p.MaxButtons = b.Buttons, b.MaxButtons
		out = append(out, p)
	}
	return out, pgstore.Wrap("promo plans", rows.Err())
}

// Save implements Store.
func (s *PGStore) Save(ctx context.Context, p Stored) error {
	raw, err := json.Marshal(body{Buttons: p.Buttons, MaxButtons: p.MaxButtons})
	if err != nil {
		return fmt.Errorf("promoplan: encoding the plan: %w", err)
	}
	_, err = s.pool.Exec(ctx, `insert into promo_plans (provider, rev, valid_until, plan, pulled_at)
		values ($1, $2, $3, $4::jsonb, $5)
		on conflict (instance_id, provider) do update
		set rev = excluded.rev, valid_until = excluded.valid_until, plan = excluded.plan, pulled_at = excluded.pulled_at`,
		p.Provider, p.Rev, p.ValidUntil, string(raw), p.PulledAt)
	return pgstore.Wrap("save promo plan", err)
}

// Extend implements Store.
func (s *PGStore) Extend(ctx context.Context, provider string, rev int64, validUntil, pulledAt time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update promo_plans set valid_until = $3, pulled_at = $4 where provider = $1 and rev = $2`,
		provider, rev, validUntil, pulledAt)
	return tag.RowsAffected() == 1, pgstore.Wrap("extend promo plan", err)
}

// Delete implements Store.
func (s *PGStore) Delete(ctx context.Context, provider string) error {
	_, err := s.pool.Exec(ctx, `delete from promo_plans where provider = $1`, provider)
	return pgstore.Wrap("delete promo plan", err)
}

// Retain implements Store.
func (s *PGStore) Retain(ctx context.Context, providers []string) error {
	if providers == nil {
		providers = []string{} // a NULL array would match nothing, and so delete nothing
	}
	_, err := s.pool.Exec(ctx, `delete from promo_plans where not (provider = any($1))`, providers)
	return pgstore.Wrap("retain promo plans", err)
}

// DropExpired implements Store.
func (s *PGStore) DropExpired(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `delete from promo_plans where valid_until <= $1`, now)
	return pgstore.Wrap("drop expired promo plans", err)
}
