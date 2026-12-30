package payments

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Opening is what the payer is shown.
type Opening struct {
	Payment Payment
	// Card is where to send money (card only).
	Card *ShownCard
	// Address is the wallet address (ton, tron).
	Address string
	// URL is the gateway's page.
	URL string
	// Until is when the card's sum or the page stops being held; zero: never.
	Until time.Time
	// SMS: the exact sum confirms itself, so the payer is told to send it.
	SMS bool
}

// ShownCard is a card as the payer sees it: the full number, to copy.
type ShownCard struct{ Number, Holder, Bank string }

const defaultDeadline = time.Hour

// Open starts a payment of an order by a method, or returns the one already
// open. Paying from the wallet settles at once.
func (e *Engine) Open(ctx context.Context, order string, user int64, kind string) (Opening, error) {
	if kind == KindWallet {
		p, err := e.PayFromWallet(ctx, order, user)
		return Opening{Payment: p}, err
	}
	info, ok := e.kind(kind)
	if !ok {
		return Opening{}, ErrNotOffered
	}
	if info.Online {
		return e.openOnline(ctx, order, user, kind)
	}
	return e.openManual(ctx, order, user, kind)
}

// openRow finds the open payment of an order by a kind and locks it.
func (e *Engine) openRow(ctx context.Context, tx pgx.Tx, order string, user int64, kind string) (detail, bool, error) {
	d, err := e.scanDetail(tx.QueryRow(ctx, `select `+detailCols+` from pay_details
		where order_ref = $1 and kind = $2 and user_id = $3 and state = 'open' and reference = '' and not superseded
		order by payment_id desc limit 1 for update`, order, kind, user))
	if errors.Is(err, ErrNotFound) {
		return detail{}, false, nil
	}
	return d, err == nil, err
}

// prepare locks the order and the method and says what the method asks.
func (e *Engine) prepare(ctx context.Context, tx pgx.Tx, order string, user int64, kind string) (Due, Method, int64, string, error) {
	due, err := e.c.Orders.Payable(ctx, tx, order, user)
	if err != nil {
		return due, Method{}, 0, "", err
	}
	lock := ""
	if kind == KindCard {
		lock = " for update" // one card pick and one unique sum at a time
	}
	m, err := e.methodBy(ctx, tx, `kind = $1`+lock, kind)
	if errors.Is(err, ErrNotFound) {
		return due, m, 0, "", ErrNotOffered
	}
	if err != nil {
		return due, m, 0, "", err
	}
	amount, currency, err := e.offer(ctx, tx, m, due, user)
	return due, m, amount, currency, err
}

func (e *Engine) newDetail(order string, user int64, m Method, due Due, asked int64, currency string) detail {
	return detail{Payment: Payment{Order: order, User: user, Kind: m.Kind, State: Open, Price: due.Amount,
		Currency: due.Currency, Asked: asked, AskedCurrency: currency, Title: due.Title, CreatedAt: e.now()}, MethodID: m.ID}
}

// create writes the product's row and ours.
func (e *Engine) create(ctx context.Context, tx pgx.Tx, d *detail) error {
	id, err := e.c.Orders.Record(ctx, tx, d.Payment, "")
	if err != nil {
		return err
	}
	if id <= 0 {
		return errors.New("payments: the product made no payment row")
	}
	d.ID, d.Code = id, e.c.Codes.Code(id)
	if err := e.insertDetail(ctx, tx, *d); err != nil {
		return err
	}
	return e.event(ctx, tx, d.ID, EventOpened, d.User, d.Kind)
}

func (e *Engine) openManual(ctx context.Context, order string, user int64, kind string) (Opening, error) {
	var out Opening
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		due, m, amount, currency, err := e.prepare(ctx, tx, order, user, kind)
		if err != nil {
			return err
		}
		old, found, err := e.openRow(ctx, tx, order, user, kind)
		if err != nil {
			return err
		}
		if found && old.Price == due.Amount && old.Currency == due.Currency {
			out, err = e.reshow(ctx, tx, m, &old)
			if !errors.Is(err, ErrNoRoom) {
				return err
			}
		}
		if found {
			if err := e.closeTx(ctx, tx, &old, 0); err != nil {
				return err
			}
		}
		out, err = e.newManual(ctx, tx, m, e.newDetail(order, user, m, due, amount, currency))
		return err
	})
	if err != nil {
		return Opening{}, err
	}
	return out, nil
}

// newManual writes a new card or wallet-address payment.
func (e *Engine) newManual(ctx context.Context, tx pgx.Tx, m Method, d detail) (Opening, error) {
	var out Opening
	var err error
	switch d.Kind {
	case KindCard:
		err = e.pickCard(ctx, tx, m, &d, &out)
	case KindTON, KindTRON:
		out.Address = m.Values[FieldAddress]
	}
	if err != nil {
		return out, err
	}
	if err := e.create(ctx, tx, &d); err != nil {
		return out, err
	}
	if d.Kind == KindCard {
		if _, err := tx.Exec(ctx, `update pay_details set page_expires = $2 where payment_id = $1`, d.ID, out.Until); err != nil {
			return out, err
		}
	}
	out.Payment = d.Payment
	return out, nil
}

func deadline(m Method) time.Duration {
	if n, err := strconv.Atoi(m.Values[FieldDeadline]); err == nil && n > 0 {
		return time.Duration(n) * time.Minute
	}
	return defaultDeadline
}

// reshow gives an open payment back: the same sum, and for a card the same
// card, held again when it still has room.
func (e *Engine) reshow(ctx context.Context, tx pgx.Tx, m Method, d *detail) (Opening, error) {
	out := Opening{Payment: d.Payment}
	switch d.Kind {
	case KindTON, KindTRON:
		out.Address = m.Values[FieldAddress]
	case KindCard:
		cards, err := e.cards(ctx, tx, m.ID, d.ID)
		if err != nil {
			return out, err
		}
		i := slices.IndexFunc(cards, func(c Card) bool { return c.ID == d.CardID })
		if i < 0 || !cards[i].room(d.Asked) {
			return out, ErrNoRoom
		}
		c := cards[i]
		out.Card, out.SMS = &ShownCard{c.Number, c.Holder, c.Bank}, d.Asked > d.Price
		out.Until = e.now().Add(deadline(m))
		if _, err := tx.Exec(ctx, `update pay_details set page_expires = $2, updated_at = $3 where payment_id = $1`, d.ID, out.Until, e.now()); err != nil {
			return out, err
		}
	}
	return out, nil
}

// pickCard chooses one card with room at random and, with the bank's SMS on,
// a sum no live or recent payment asks. The caller holds the method's lock.
func (e *Engine) pickCard(ctx context.Context, tx pgx.Tx, m Method, d *detail, out *Opening) error {
	sms := d.Currency == "IRT" && e.smsOn(ctx, m)
	if sms {
		sum, err := e.uniqueSum(ctx, tx, d.Price)
		if err != nil {
			return err
		}
		d.Asked = sum
	}
	cards, err := e.cards(ctx, tx, m.ID, 0)
	if err != nil {
		return err
	}
	cards = slices.DeleteFunc(cards, func(c Card) bool { return !c.room(d.Asked) })
	if len(cards) == 0 {
		return ErrNoRoom
	}
	c := cards[pick(len(cards))]
	if _, err := tx.Exec(ctx, `update pay_cards set shown_at = coalesce(shown_at, $2) where id = $1`, c.ID, e.now()); err != nil {
		return err
	}
	d.CardID = c.ID
	out.Card, out.SMS, out.Until = &ShownCard{c.Number, c.Holder, c.Bank}, sms, e.now().Add(deadline(m))
	return nil
}

func (e *Engine) smsOn(ctx context.Context, m Method) bool {
	v := m.Values[FieldSMS]
	return (v == "1" || v == "true") && e.on(ctx, FeatureSMS)
}

// How long a sum stays taken after its payment closed, and the most toman
// added to tell transfers apart.
const (
	sumMemory = 72 * time.Hour
	sumSpread = 999
)

func (e *Engine) uniqueSum(ctx context.Context, tx pgx.Tx, price int64) (int64, error) {
	rows, err := tx.Query(ctx, `select asked_minor from pay_details where kind = 'card' and asked_minor between $1 and $2
		and (state in ('open', 'review', 'held') or created_at > $3)`, price+1, price+sumSpread, e.now().Add(-sumMemory))
	if err != nil {
		return 0, err
	}
	taken := map[int64]bool{}
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return 0, err
		}
		taken[n] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var free []int64
	for n := price + 1; n <= price+sumSpread; n++ {
		if !taken[n] {
			free = append(free, n)
		}
	}
	if len(free) == 0 {
		return 0, ErrNoRoom
	}
	return free[pick(len(free))], nil
}
