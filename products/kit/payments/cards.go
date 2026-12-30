package payments

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/card"
)

// MaxCards is the most cards one method holds.
const MaxCards = 20

// Card is one card of the card-to-card method.
type Card struct {
	ID       int64
	Number   string // full: mask it before it leaves the bot
	Holder   string
	Bank     string
	DailyCap int64 // toman; 0: none
	Enabled  bool
	Position int
	Shown    bool // somebody saw it: it is only switched off, never deleted
	Used     int64
}

// tehran is the day a card's daily cap counts in.
func tehran() *time.Location {
	if l, err := time.LoadLocation("Asia/Tehran"); err == nil {
		return l
	}
	return time.FixedZone("IRST", 3*3600+1800)
}

func dayStart(t time.Time) time.Time {
	zone := tehran()
	y, m, d := t.In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, zone)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// cards reads a method's cards with what each has taken today, leaving out
// the payment except.
func (e *Engine) cards(ctx context.Context, q querier, method, except int64) ([]Card, error) {
	now := e.now()
	rows, err := q.Query(ctx, `select c.id, c.number, c.holder, c.bank, c.daily_cap_minor, c.enabled, c.position,
			c.shown_at is not null,
			coalesce((select sum(d.asked_minor) from pay_details d where d.card_id = c.id and d.payment_id <> $2
				and d.created_at >= $3 and (d.state in ('review', 'held', 'paid') or (d.state = 'open' and d.page_expires > $4))), 0)
		from pay_cards c where c.method_id = $1 order by c.position, c.id`, method, except, dayStart(now), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		var c Card
		if err := rows.Scan(&c.ID, &c.Number, &c.Holder, &c.Bank, &c.DailyCap, &c.Enabled, &c.Position, &c.Shown, &c.Used); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (c Card) room(amount int64) bool {
	return c.Enabled && (c.DailyCap == 0 || c.Used+amount <= c.DailyCap)
}

// Cards lists the card method's cards; never nil.
func (e *Engine) Cards(ctx context.Context) ([]Card, error) {
	m, err := e.Method(ctx, KindCard)
	if errors.Is(err, ErrNotFound) {
		return []Card{}, nil
	}
	if err != nil {
		return nil, err
	}
	return e.cards(ctx, e.c.DB, m.ID, 0)
}

// CardInput is what the owner saves of a card; ID 0 adds one. The number of a
// card that was shown cannot change: an empty Number keeps it.
type CardInput struct {
	ID       int64
	Number   string
	Holder   string
	Bank     string
	DailyCap int64
	Enabled  bool
}

// SaveCard adds or changes a card. The card method must exist.
func (e *Engine) SaveCard(ctx context.Context, in CardInput) (int64, error) {
	number := ""
	if strings.TrimSpace(in.Number) != "" || in.ID == 0 {
		n, err := card.Parse(in.Number)
		if err != nil {
			return 0, invalid("the card number is wrong")
		}
		number = n
	}
	if in.DailyCap < 0 || len([]rune(in.Holder)) > 64 || len([]rune(in.Bank)) > 64 {
		return 0, invalid("holder, bank or daily cap")
	}
	id := in.ID
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		m, err := e.methodBy(ctx, tx, `kind = $1 for update`, KindCard)
		if err != nil {
			return err
		}
		if in.ID == 0 {
			id, err = addCard(ctx, tx, m.ID, number, in)
		} else {
			err = changeCard(ctx, tx, m.ID, number, in)
		}
		if unique(err) {
			return invalid("this card is already there")
		}
		return err
	})
	return id, err
}

func addCard(ctx context.Context, tx pgx.Tx, method int64, number string, in CardInput) (int64, error) {
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from pay_cards where method_id = $1`, method).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxCards {
		return 0, invalid("at most %d cards", MaxCards)
	}
	var id int64
	err := tx.QueryRow(ctx, `insert into pay_cards (method_id, number, holder, bank, daily_cap_minor, enabled, position)
		values ($1,$2,$3,$4,$5,$6,$7) returning id`, method, number, in.Holder, in.Bank, in.DailyCap, in.Enabled, n+1).Scan(&id)
	return id, err
}

func changeCard(ctx context.Context, tx pgx.Tx, method int64, number string, in CardInput) error {
	var old string
	var shown bool
	err := tx.QueryRow(ctx, `select number, shown_at is not null from pay_cards where id = $1 and method_id = $2 for update`,
		in.ID, method).Scan(&old, &shown)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if number == "" {
		number = old
	}
	if shown && number != old {
		return invalid("a card that was shown keeps its number: switch it off and add the new one")
	}
	_, err = tx.Exec(ctx, `update pay_cards set number=$2, holder=$3, bank=$4, daily_cap_minor=$5, enabled=$6 where id=$1`,
		in.ID, number, in.Holder, in.Bank, in.DailyCap, in.Enabled)
	return err
}

// RemoveCard deletes a card nobody has seen, and switches one that was shown
// off; deleted reports which.
func (e *Engine) RemoveCard(ctx context.Context, id int64) (deleted bool, err error) {
	err = e.inTx(ctx, func(tx pgx.Tx) error {
		var shown bool
		err := tx.QueryRow(ctx, `select shown_at is not null from pay_cards where id = $1 for update`, id).Scan(&shown)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if shown {
			_, err = tx.Exec(ctx, `update pay_cards set enabled = false where id = $1`, id)
			return err
		}
		deleted = true
		_, err = tx.Exec(ctx, `delete from pay_cards where id = $1`, id)
		return err
	})
	return deleted, err
}
