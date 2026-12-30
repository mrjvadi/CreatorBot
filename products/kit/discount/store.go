package discount

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mrjvadi/products/kit/pgstore"
)

// DB is the product's pool, already scoped to one instance.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Config is what a product says about its database.
type Config struct {
	DB DB
	// Instance is the SQL expression naming the instance this connection
	// serves, e.g. "vpn_current_instance()".
	Instance string
	// Wrap maps a driver error to the product's store errors; nil uses
	// pgstore.Wrap, with a foreign-key violation read as a conflict.
	Wrap func(op string, err error) error
	// Switch is the settings row ("0" or "1") that turns codes on and off, and
	// DefaultOn the state while nobody has chosen. While off no new use is
	// taken; uses already held stay. Without a Switch codes are always on.
	Switch    string
	DefaultOn bool
}

// rowQuerier is the pool or one of its transactions.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Codes) enabled(ctx context.Context, q rowQuerier) (bool, error) {
	if s.c.Switch == "" {
		return true, nil
	}
	var v string
	err := q.QueryRow(ctx, `select value from settings where key = $1`, s.c.Switch).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.c.DefaultOn, nil
	}
	if err != nil {
		return false, s.c.Wrap("discount switch", err)
	}
	return v == "1" || (v != "0" && s.c.DefaultOn), nil
}

// Codes is one instance's discount codes.
type Codes struct{ c Config }

// New builds it.
func New(c Config) *Codes {
	if c.Wrap == nil {
		c.Wrap = wrap
	}
	return &Codes{c: c}
}

func wrap(op string, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return errors.Join(pgstore.Wrap(op, pgstore.ErrConflict), err)
	}
	return pgstore.Wrap(op, err)
}

const columns = `c.id, c.code, coalesce(c.percent, 0), coalesce(c.amount_minor, 0), c.currency, c.max_uses, c.per_user,
	c.min_order_minor, c.expires_at, c.enabled, c.created_at,
	(select count(*) from discount_uses u where u.instance_id = c.instance_id and u.code_id = c.id and u.released_at is null)`

func scan(r pgx.Row) (Discount, error) {
	var d Discount
	err := r.Scan(&d.ID, &d.Code, &d.Percent, &d.Amount, &d.Currency, &d.MaxUses, &d.PerUser, &d.MinOrder,
		&d.ExpiresAt, &d.Enabled, &d.CreatedAt, &d.Used)
	return d, err
}

// Discounts lists the codes, newest first.
func (s *Codes) Discounts(ctx context.Context) ([]Discount, error) {
	rows, err := s.c.DB.Query(ctx, `select `+columns+` from discount_codes c order by c.id desc`)
	if err != nil {
		return nil, s.c.Wrap("discounts", err)
	}
	defer rows.Close()
	out := []Discount{}
	for rows.Next() {
		d, err := scan(rows)
		if err != nil {
			return nil, s.c.Wrap("discounts", err)
		}
		out = append(out, d)
	}
	return out, s.c.Wrap("discounts", rows.Err())
}

// SaveDiscount creates a code (id 0) or replaces an existing one. Orders
// already made keep what they were sold for.
func (s *Codes) SaveDiscount(ctx context.Context, d Discount) (Discount, error) {
	d.Code = NormalizeCode(d.Code)
	if err := d.Check(); err != nil {
		return Discount{}, err
	}
	args := []any{d.Code, d.Percent, d.Amount, d.Currency, d.MaxUses, d.PerUser, d.MinOrder, d.ExpiresAt, d.Enabled}
	q := `insert into discount_codes (code, percent, amount_minor, currency, max_uses, per_user, min_order_minor, expires_at, enabled)
		values ($1, nullif($2::int, 0), nullif($3::bigint, 0), $4, $5, $6, $7, $8, $9) returning id`
	if d.ID != 0 {
		q = `update discount_codes set code = $1, percent = nullif($2::int, 0), amount_minor = nullif($3::bigint, 0), currency = $4,
			max_uses = $5, per_user = $6, min_order_minor = $7, expires_at = $8, enabled = $9 where id = $10 returning id`
		args = append(args, d.ID)
	}
	var id int
	if err := s.c.DB.QueryRow(ctx, q, args...).Scan(&id); err != nil {
		return Discount{}, s.c.Wrap("save discount", err)
	}
	out, err := scan(s.c.DB.QueryRow(ctx, `select `+columns+` from discount_codes c where c.id = $1`, id))
	return out, s.c.Wrap("discount", err)
}

// DeleteDiscount removes a code that no order ever took; a used one is a
// conflict (switch it off instead).
func (s *Codes) DeleteDiscount(ctx context.Context, id int) error {
	tag, err := s.c.DB.Exec(ctx, `delete from discount_codes where id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return s.c.Wrap("delete discount", err)
}

// HasLiveDiscount reports whether any code could be entered now.
func (s *Codes) HasLiveDiscount(ctx context.Context, now time.Time) (bool, error) {
	if on, err := s.enabled(ctx, s.c.DB); err != nil || !on {
		return false, err
	}
	var ok bool
	err := s.c.DB.QueryRow(ctx, `select exists (select 1 from discount_codes where enabled and (expires_at is null or expires_at > $1))`, now).Scan(&ok)
	return ok, s.c.Wrap("live discount", err)
}
