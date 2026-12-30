package channels

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
)

// PG is the shared part of a product's `channels` table: chat_id, title,
// username, state, reason, is_admin, the four can_* columns, added_by,
// lost_at and the two timestamps. instance_id comes from the column default
// and Row-Level Security, as in every table of the products, so nothing here
// filters on it. A product keeps its own columns in tables of its own.
type PG struct{ Pool *pgxpool.Pool }

const cols = `chat_id, title, username, state, reason, is_admin, can_invite_users, can_post_messages,
	can_edit_messages, can_delete_messages, added_by, lost_at, created_at, updated_at`

func scan(r pgx.Row) (Channel, error) {
	var c Channel
	err := r.Scan(&c.ChatID, &c.Title, &c.Username, &c.State, &c.Reason, &c.IsAdmin, &c.Rights.InviteUsers,
		&c.Rights.PostMessages, &c.Rights.EditMessages, &c.Rights.DeleteMessage, &c.AddedBy, &c.LostAt, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

// Channel returns one chat or pgstore.ErrNotFound.
func (p PG) Channel(ctx context.Context, chatID int64) (Channel, error) {
	c, err := scan(p.Pool.QueryRow(ctx, `select `+cols+` from channels where chat_id = $1`, chatID))
	return c, pgstore.Wrap("channel", err)
}

// Channels lists them by title.
func (p PG) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := p.Pool.Query(ctx, `select `+cols+` from channels order by title, chat_id`)
	if err != nil {
		return nil, pgstore.Wrap("channels", err)
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, pgstore.Wrap("channels", err)
		}
		out = append(out, c)
	}
	return out, pgstore.Wrap("channels", rows.Err())
}

// Observe records the bot's standing in a chat: a new chat is added, a known
// one has its title, username and rights refreshed, and its state follows the
// standing. The state flip is decided on the locked row, so a loss or a
// recovery is reported once (the owner gets one message, not one per update).
func (p PG) Observe(ctx context.Context, o Observation) (Outcome, error) {
	if o.ChatID >= 0 {
		return Outcome{}, fmt.Errorf("%w: a channel or group has a negative id", pgstore.ErrInvalid)
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Outcome{}, pgstore.Wrap("observe", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prev string
	err = tx.QueryRow(ctx, `select state from channels where chat_id = $1 for update`, o.ChatID).Scan(&prev)
	var c Channel
	created := false
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		c, err = insert(ctx, tx, o)
		created = true
	case err == nil:
		c, err = update(ctx, tx, o)
	}
	if err != nil {
		return Outcome{}, pgstore.Wrap("observe", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Outcome{}, pgstore.Wrap("observe", err)
	}
	return Outcome{Channel: c, Created: created, WentLost: prev == StateOK && !o.OK, Recovered: prev == StateLost && o.OK}, nil
}

func update(ctx context.Context, tx pgx.Tx, o Observation) (Channel, error) {
	return scan(tx.QueryRow(ctx, `update channels set title = $2, username = $3, state = $4, reason = $5,
		is_admin = $6, can_invite_users = $7, can_post_messages = $8, can_edit_messages = $9, can_delete_messages = $10,
		lost_at = case when $4 = 'lost' then coalesce(lost_at, $11) else null end, updated_at = now()
		where chat_id = $1 returning `+cols,
		o.ChatID, o.Title, o.Username, stateOf(o.OK), o.Reason, o.IsAdmin, o.Rights.InviteUsers, o.Rights.PostMessages,
		o.Rights.EditMessages, o.Rights.DeleteMessage, o.At))
}

// insert adds a chat seen for the first time. The row was absent under the
// lock above; the primary key refuses a second one if another connection
// added it in between (the caller sees ErrConflict and the next update
// corrects it).
func insert(ctx context.Context, tx pgx.Tx, o Observation) (Channel, error) {
	return scan(tx.QueryRow(ctx, `insert into channels (chat_id, title, username, state, reason, is_admin, can_invite_users,
		can_post_messages, can_edit_messages, can_delete_messages, added_by, lost_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, case when $4 = 'lost' then $12::timestamptz end)
		returning `+cols,
		o.ChatID, o.Title, o.Username, stateOf(o.OK), o.Reason, o.IsAdmin, o.Rights.InviteUsers, o.Rights.PostMessages,
		o.Rights.EditMessages, o.Rights.DeleteMessage, o.By, o.At))
}
