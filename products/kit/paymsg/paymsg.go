// Package paymsg keeps the bot messages that show a payment (the payer's
// "waiting for approval" message and every admin's notice with the receipt)
// so one decision can edit all of them: the payer's says confirmed or
// rejected, each admin's says who decided and loses its buttons. It is the
// shape the uploader proved for card-to-card payments with a receipt photo.
//
// The product owns the table:
//
//	payment_messages (instance_id, payment_id bigint, chat_id bigint, message_id bigint,
//	                  role text ('user'|'admin'), media boolean, created_at timestamptz default now(),
//	                  primary key (instance_id, payment_id, chat_id, message_id))
//
// Receipts: the same picture must not pay twice. Telegram's file_unique_id is
// the same for the same picture whoever sends it, so the product stores
// RefPrefix+file_unique_id as the payment's reference and puts a partial
// unique index on (method, reference) for live payments.
package paymsg

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/pgstore"
)

// RefPrefix starts the reference of a payment proved by a receipt photo.
const RefPrefix = "photo:"

// Roles of a tracked message.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// Message is one bot message that shows a payment.
type Message struct {
	ChatID    int64
	MessageID int64
	Role      string
	Media     bool // the text is a caption (editMessageCaption)
}

// DB is a pool or a transaction.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Record remembers a message that shows a payment. Recording one twice is a no-op.
func Record(ctx context.Context, db DB, paymentID int64, m Message) error {
	_, err := db.Exec(ctx, `
		insert into payment_messages (payment_id, chat_id, message_id, role, media)
		values ($1, $2, $3, $4, $5) on conflict do nothing`, paymentID, m.ChatID, m.MessageID, m.Role, m.Media)
	return pgstore.Wrap("record payment message", err)
}

// List returns the messages recorded for a payment, oldest first.
func List(ctx context.Context, db DB, paymentID int64) ([]Message, error) {
	rows, err := db.Query(ctx, `select chat_id, message_id, role, media from payment_messages
		where payment_id = $1 order by created_at, message_id`, paymentID)
	if err != nil {
		return nil, pgstore.Wrap("list payment messages", err)
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ChatID, &m.MessageID, &m.Role, &m.Media); err != nil {
			return nil, pgstore.Wrap("list payment messages", err)
		}
		out = append(out, m)
	}
	return out, pgstore.Wrap("list payment messages", rows.Err())
}

// Editor is the part of the Bot API the edit needs.
type Editor interface {
	EditMessageText(ctx context.Context, chatID, messageID int64, text string, kb *tg.InlineKeyboardMarkup) error
	EditMessageCaption(ctx context.Context, chatID, messageID int64, caption string, kb *tg.InlineKeyboardMarkup) error
}

// NoButtons is what removes an inline keyboard when passed to an edit (an
// empty, non-nil keyboard).
func NoButtons() *tg.InlineKeyboardMarkup {
	return &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{}}
}

// EditAll edits every message to the text textFor gives it and removes the
// buttons. A message that cannot be edited (too old, deleted, already shows
// the text) is logged and skipped: the decision itself is already made.
func EditAll(ctx context.Context, ed Editor, msgs []Message, textFor func(Message) string, log *slog.Logger) {
	for _, m := range msgs {
		text := textFor(m)
		var err error
		if m.Media {
			err = ed.EditMessageCaption(ctx, m.ChatID, m.MessageID, text, NoButtons())
		} else {
			err = ed.EditMessageText(ctx, m.ChatID, m.MessageID, text, NoButtons())
		}
		if err != nil && log != nil {
			log.Info("payment message not edited", "chat", m.ChatID, "message", m.MessageID, "err", err)
		}
	}
}
