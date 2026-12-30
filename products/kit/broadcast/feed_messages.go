package broadcast

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The messages a broadcast sent, kept so they can be deleted.

// RecordBroadcastMessage remembers a sent message, to be deleted on a timer
// (deleteAfter > 0) or on request. One whose deletion was already requested is
// due at once.
func (f *Feed) RecordBroadcastMessage(ctx context.Context, broadcastID, telegramID, messageID int64, deleteAfter time.Duration) error {
	_, err := f.c.DB.Exec(ctx, `
		insert into broadcast_messages (broadcast_id, telegram_id, message_id, delete_at)
		values ($1, $2, $3,
		        case when exists (select 1 from `+f.t+` where id = $1 and delete_requested_at is not null)
		             then now()
		             when $4 <> 0 then now() + $4 * interval '1 second' end)
		on conflict (instance_id, broadcast_id, telegram_id, message_id) do nothing`,
		broadcastID, telegramID, messageID, int(deleteAfter/time.Second))
	return f.c.Wrap("record broadcast message", err)
}

// PendingDelete is one broadcast message whose time has come.
type PendingDelete struct {
	BroadcastID int64
	TelegramID  int64
	MessageID   int64
}

// PendingBroadcastDeletes lists messages due for deletion, on the database clock.
func (f *Feed) PendingBroadcastDeletes(ctx context.Context, limit int) ([]PendingDelete, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := f.c.DB.Query(ctx, `select broadcast_id, telegram_id, message_id from broadcast_messages
		where deleted_at is null and delete_at <= now() order by delete_at limit $1`, limit)
	if err != nil {
		return nil, f.fail("pending broadcast deletes", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PendingDelete])
	if err != nil {
		return nil, f.fail("pending broadcast deletes", err)
	}
	return out, nil
}

// MarkBroadcastMessageDeleted records that one message is gone.
func (f *Feed) MarkBroadcastMessageDeleted(ctx context.Context, broadcastID, telegramID, messageID int64) error {
	_, err := f.c.DB.Exec(ctx, `update broadcast_messages set deleted_at = now()
		where broadcast_id = $1 and telegram_id = $2 and message_id = $3 and deleted_at is null`,
		broadcastID, telegramID, messageID)
	return f.c.Wrap("mark broadcast message deleted", err)
}

// RequestBroadcastDelete asks for every message a broadcast sent to be deleted
// now, stopping it first if it is still sending. It returns how many are due.
func (f *Feed) RequestBroadcastDelete(ctx context.Context, id int64) (int, error) {
	tx, err := f.c.DB.Begin(ctx)
	if err != nil {
		return 0, f.fail("request broadcast delete", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		update `+f.t+`
		   set delete_requested_at = coalesce(delete_requested_at, now()),
		       status = case when status in ('queued', 'running') or paused_at is not null and status = 'ready'
		                     then 'cancelled' else status end,
		       finished_at = case when status in ('queued', 'running') or paused_at is not null and status = 'ready'
		                          then now() else finished_at end
		 where id = $1 and status <> 'awaiting' and (status <> 'ready' or paused_at is not null)`, id)
	if err != nil {
		return 0, f.fail("request broadcast delete", err)
	}
	if tag.RowsAffected() == 0 {
		return 0, f.fail("request broadcast delete", pgx.ErrNoRows)
	}
	tag, err = tx.Exec(ctx, `update broadcast_messages set delete_at = now() where broadcast_id = $1 and deleted_at is null`, id)
	if err != nil {
		return 0, f.fail("request broadcast delete", err)
	}
	return int(tag.RowsAffected()), f.c.Wrap("request broadcast delete", tx.Commit(ctx))
}
