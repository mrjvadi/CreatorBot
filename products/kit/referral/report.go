package referral

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Invited is one inviter's numbers. Earned is what their rewards are worth
// after reversals, per currency.
type Invited struct {
	Inviter int64
	Name    string
	Invited int
	Earned  map[string]int64
}

// Filter narrows Referrals; zero values mean any.
type Filter struct {
	User   int64
	Before int64 // keyset: inviter ids below
	Limit  int
}

// Referrals lists inviters, highest id first.
func (p *Program) Referrals(ctx context.Context, f Filter) ([]Invited, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	name := `''`
	if p.c.NameColumn != "" {
		name = `coalesce((select i.` + pgx.Identifier{p.c.NameColumn}.Sanitize() + ` from users i where i.telegram_id = u.invited_by), '')`
	}
	rows, err := p.c.DB.Query(ctx, `select u.invited_by, count(*), `+name+`
		from users u
		where u.invited_by is not null and ($1::bigint = 0 or u.invited_by = $1) and ($2::bigint = 0 or u.invited_by < $2)
		group by u.invited_by order by u.invited_by desc limit $3`, f.User, f.Before, f.Limit)
	if err != nil {
		return nil, p.c.Wrap("referrals", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invited, error) {
		var v Invited
		return v, r.Scan(&v.Inviter, &v.Invited, &v.Name)
	})
	if err != nil {
		return nil, p.c.Wrap("referrals", err)
	}
	for i := range out {
		if out[i].Earned, err = p.ReferralEarned(ctx, out[i].Inviter); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []Invited{}
	}
	return out, nil
}

// ReferralEarned is what an inviter has earned, per currency.
func (p *Program) ReferralEarned(ctx context.Context, inviter int64) (map[string]int64, error) {
	return p.sums(ctx, "referral earned", `select currency, coalesce(sum(amount_minor - reversed_minor), 0) from referral_rewards
		where inviter_id = $1 group by currency`, inviter)
}

// ReferralCount is how many customers an inviter brought.
func (p *Program) ReferralCount(ctx context.Context, inviter int64) (int, error) {
	var n int
	err := p.c.DB.QueryRow(ctx, `select count(*) from users where invited_by = $1`, inviter).Scan(&n)
	return n, p.c.Wrap("referral count", err)
}

// ReferralTotals is every reward ever paid and taken back, per currency.
func (p *Program) ReferralTotals(ctx context.Context) (paid, reversed map[string]int64, err error) {
	if paid, err = p.sums(ctx, "referral totals", `select currency, coalesce(sum(amount_minor), 0) from referral_rewards group by currency`); err != nil {
		return nil, nil, err
	}
	reversed, err = p.sums(ctx, "referral totals", `select currency, coalesce(sum(reversed_minor), 0) from referral_rewards group by currency`)
	return paid, reversed, err
}

func (p *Program) sums(ctx context.Context, op, q string, args ...any) (map[string]int64, error) {
	rows, err := p.c.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, p.c.Wrap(op, err)
	}
	out := map[string]int64{}
	var k string
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&k, &n}, func() error { out[k] = n; return nil })
	return out, p.c.Wrap(op, err)
}
