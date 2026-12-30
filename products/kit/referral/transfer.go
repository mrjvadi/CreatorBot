package referral

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Invitations and rewards as a product's backup carries them.

// Invitation is who invited whom.
type Invitation struct {
	User      int64 `json:"user_id"`
	InvitedBy int64 `json:"invited_by"`
}

// RewardRecord is one reward already given.
type RewardRecord struct {
	Order      string     `json:"order"`
	Inviter    int64      `json:"inviter_id"`
	Invitee    int64      `json:"invitee_id"`
	Amount     int64      `json:"amount_minor"`
	Currency   string     `json:"currency"`
	CreatedAt  time.Time  `json:"created_at"`
	ReversedAt *time.Time `json:"reversed_at,omitempty"`
	Reversed   int64      `json:"reversed_minor,omitempty"`
}

// Export reads the invitations and rewards inside tx.
func Export(ctx context.Context, tx pgx.Tx) ([]Invitation, []RewardRecord, error) {
	rows, err := tx.Query(ctx, `select telegram_id, invited_by from users where invited_by is not null order by telegram_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("referral: export invitations: %w", err)
	}
	invited, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Invitation])
	if err != nil {
		return nil, nil, fmt.Errorf("referral: export invitations: %w", err)
	}
	rows, err = tx.Query(ctx, `select order_id, inviter_id, invitee_id, amount_minor, currency, created_at, reversed_at, reversed_minor
		from referral_rewards order by created_at, order_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("referral: export rewards: %w", err)
	}
	rewards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RewardRecord])
	if err != nil {
		return nil, nil, fmt.Errorf("referral: export rewards: %w", err)
	}
	return invited, rewards, nil
}

// Import restores invitations and rewards inside tx. insertUser creates the
// product's row for a user it has never seen, holding the inviter; a user who
// already has an inviter keeps it. rename maps an order named in the file to
// the name it has here. It returns how many of each were added.
func Import(ctx context.Context, tx pgx.Tx, invited []Invitation, rewards []RewardRecord,
	insertUser string, rename func(ctx context.Context, tx pgx.Tx, order string, user int64) (string, error)) (int, int, error) {
	invitations, err := importInvitations(ctx, tx, invited, insertUser)
	if err != nil {
		return invitations, 0, fmt.Errorf("referral: import invitations: %w", err)
	}
	added := 0
	for _, r := range rewards {
		if r.Amount <= 0 || r.Reversed < 0 || r.Reversed > r.Amount {
			continue
		}
		order, err := rename(ctx, tx, r.Order, r.Invitee)
		if err != nil {
			return invitations, added, fmt.Errorf("referral: import rewards: %w", err)
		}
		tag, err := tx.Exec(ctx, `insert into referral_rewards (order_id, inviter_id, invitee_id, amount_minor, currency, created_at, reversed_at, reversed_minor)
			values ($1, $2, $3, $4, $5, $6, $7, $8) on conflict (instance_id, order_id) do nothing`,
			order, r.Inviter, r.Invitee, r.Amount, r.Currency, r.CreatedAt, r.ReversedAt, r.Reversed)
		if err != nil {
			return invitations, added, fmt.Errorf("referral: import rewards: %w", err)
		}
		added += int(tag.RowsAffected())
	}
	return invitations, added, nil
}

func importInvitations(ctx context.Context, tx pgx.Tx, invited []Invitation, insertUser string) (int, error) {
	added := 0
	for _, v := range invited {
		if v.User <= 0 || v.InvitedBy <= 0 || v.User == v.InvitedBy {
			continue
		}
		tag, err := tx.Exec(ctx, `update users set invited_by = $2 where telegram_id = $1 and invited_by is null`, v.User, v.InvitedBy)
		if err == nil && tag.RowsAffected() == 0 {
			tag, err = tx.Exec(ctx, insertUser, v.User, v.InvitedBy)
		}
		if err != nil {
			return added, err
		}
		added += int(tag.RowsAffected())
	}
	return added, nil
}
