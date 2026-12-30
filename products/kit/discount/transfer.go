package discount

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The codes and their uses as a product's backup carries them.

// CodeRecord is one code in a backup file.
type CodeRecord struct {
	ID        int        `json:"id"`
	Code      string     `json:"code"`
	Percent   int        `json:"percent,omitempty"`
	Amount    int64      `json:"amount_minor,omitempty"`
	Currency  string     `json:"currency,omitempty"`
	MaxUses   int        `json:"max_uses"`
	PerUser   int        `json:"per_user"`
	MinOrder  int64      `json:"min_order_minor,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Enabled   bool       `json:"enabled"`
	CreatedAt time.Time  `json:"created_at"`
}

// UseRecord is one spent use. CodeID is the id in the same file.
type UseRecord struct {
	Order     string    `json:"order"`
	CodeID    int       `json:"code_id"`
	User      int64     `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// Export reads the codes and the live uses inside tx. settled is a trusted
// condition on the use "u" that leaves out uses still only reserved (an order
// not paid yet would hold its use for ever on another instance).
func Export(ctx context.Context, tx pgx.Tx, settled string) ([]CodeRecord, []UseRecord, error) {
	rows, err := tx.Query(ctx, `select id, code, coalesce(percent, 0), coalesce(amount_minor, 0), currency, max_uses, per_user,
		min_order_minor, expires_at, enabled, created_at from discount_codes order by id`)
	if err != nil {
		return nil, nil, fmt.Errorf("discount: export codes: %w", err)
	}
	codes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CodeRecord])
	if err != nil {
		return nil, nil, fmt.Errorf("discount: export codes: %w", err)
	}
	rows, err = tx.Query(ctx, `select u.order_id, u.code_id, u.user_id, u.created_at from discount_uses u
		where u.released_at is null and (`+settled+`) order by u.created_at, u.order_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("discount: export uses: %w", err)
	}
	uses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[UseRecord])
	if err != nil {
		return nil, nil, fmt.Errorf("discount: export uses: %w", err)
	}
	return codes, uses, nil
}

// Imported counts what Import added or changed; Skipped names what it could
// not restore.
type Imported struct {
	Codes, Uses int
	Skipped     []string
}

// Import restores codes and uses inside tx. A code that already exists (the
// same text) is kept, or rewritten when overwrite is set; its uses are never
// removed. rename maps an order named in the file to the name it has here.
func Import(ctx context.Context, tx pgx.Tx, codes []CodeRecord, uses []UseRecord, overwrite bool,
	rename func(ctx context.Context, tx pgx.Tx, order string, user int64) (string, error)) (Imported, error) {
	var out Imported
	ids := map[int]int{}
	for _, c := range codes {
		var id int
		var changed bool
		err := savepoint(ctx, tx, func(sp pgx.Tx) (err error) {
			id, changed, err = importCode(ctx, sp, c, overwrite)
			return err
		})
		if err != nil {
			out.Skipped = append(out.Skipped, c.Code)
			continue
		}
		ids[c.ID] = id
		if changed {
			out.Codes++
		}
	}
	for _, u := range uses {
		id, ok := ids[u.CodeID]
		if !ok {
			continue
		}
		order, err := rename(ctx, tx, u.Order, u.User)
		if err != nil {
			return out, fmt.Errorf("discount: import uses: %w", err)
		}
		tag, err := tx.Exec(ctx, `insert into discount_uses (order_id, code_id, user_id, created_at) values ($1, $2, $3, $4)
			on conflict (instance_id, order_id) do nothing`, order, id, u.User, u.CreatedAt)
		if err != nil {
			return out, fmt.Errorf("discount: import uses: %w", err)
		}
		out.Uses += int(tag.RowsAffected())
	}
	return out, nil
}

func importCode(ctx context.Context, tx pgx.Tx, c CodeRecord, overwrite bool) (id int, changed bool, err error) {
	c.Code = NormalizeCode(c.Code)
	d := Discount{Code: c.Code, Percent: c.Percent, Amount: c.Amount, Currency: c.Currency,
		MaxUses: c.MaxUses, PerUser: c.PerUser, MinOrder: c.MinOrder}
	if err := d.Check(); err != nil {
		return 0, false, err
	}
	err = tx.QueryRow(ctx, `select id from discount_codes where code = $1`, c.Code).Scan(&id)
	found := err == nil
	switch {
	case found && !overwrite:
		return id, false, nil
	case found:
		_, err = tx.Exec(ctx, `update discount_codes set percent = nullif($2, 0), amount_minor = nullif($3::bigint, 0), currency = $4,
			max_uses = $5, per_user = $6, min_order_minor = $7, expires_at = $8, enabled = $9 where id = $1`,
			id, c.Percent, c.Amount, c.Currency, c.MaxUses, c.PerUser, c.MinOrder, c.ExpiresAt, c.Enabled)
		return id, true, err
	}
	err = tx.QueryRow(ctx, `insert into discount_codes (code, percent, amount_minor, currency, max_uses, per_user, min_order_minor,
		expires_at, enabled, created_at) values ($1, nullif($2, 0), nullif($3::bigint, 0), $4, $5, $6, $7, $8, $9, $10) returning id`,
		c.Code, c.Percent, c.Amount, c.Currency, c.MaxUses, c.PerUser, c.MinOrder, c.ExpiresAt, c.Enabled, c.CreatedAt).Scan(&id)
	return id, true, err
}

// savepoint costs a bad row that row and not the whole restore.
func savepoint(ctx context.Context, tx pgx.Tx, fn func(pgx.Tx) error) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(sp); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	return sp.Commit(ctx)
}
