package payments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The kinds of a history line.
const (
	EventOpened   = "opened"
	EventAsked    = "asked"
	EventReceipt  = "receipt"
	EventApproved = "approved"
	EventRejected = "rejected"
	EventHeld     = "held"
	EventFailed   = "failed"
	EventRefunded = "refunded"
)

// Event is one line of a payment's history. It is never changed.
type Event struct {
	Kind  string    `json:"kind"`
	Actor int64     `json:"actor"` // 0: the system
	Note  string    `json:"note"`
	At    time.Time `json:"at"`
}

func (e *Engine) event(ctx context.Context, tx pgx.Tx, payment int64, kind string, actor int64, note string) error {
	if r := []rune(note); len(r) > 300 {
		note = string(r[:300])
	}
	_, err := tx.Exec(ctx, `insert into pay_events (payment_id, kind, actor, note, at) values ($1,$2,$3,$4,$5)`,
		payment, kind, actor, note, e.now())
	return err
}

// History lists a payment's events, oldest first; never nil.
func (e *Engine) History(ctx context.Context, payment int64) ([]Event, error) {
	rows, err := e.c.DB.Query(ctx, `select kind, actor, note, at from pay_events where payment_id = $1 order by id`, payment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.Kind, &ev.Actor, &ev.Note, &ev.At); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
