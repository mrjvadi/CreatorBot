package broadcast

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// FeedSchema is the shape a product's migration must give the tables of a Feed.
// instance_id defaults to the product's identity and is under row-level
// security.
//
//	broadcasts (instance_id, id bigint identity, kind text default 'text', text text, button_title text default '',
//	   button_url text default '', auto_delete_after_s int default 0, pin bool default false, parse_html bool default false,
//	   src_chat_id bigint, src_message_id bigint, code_id text, status text default 'queued'
//	   check in (awaiting, ready, queued, running, done, cancelled, failed), paused_at timestamptz, created_by bigint,
//	   created_at timestamptz default now(), started_at timestamptz, finished_at timestamptz,
//	   total int, sent int, failed int, blocked int (all default 0), cursor bigint default 0, in_flight bigint,
//	   delete_requested_at timestamptz, limited_until timestamptz, last_error text default '',
//	   notify_chat bigint, notify_message bigint, primary key (instance_id, id))
//	broadcast_messages (instance_id, broadcast_id bigint, telegram_id bigint, message_id bigint,
//	   sent_at timestamptz default now(), delete_at timestamptz, deleted_at timestamptz,
//	   primary key (instance_id, broadcast_id, telegram_id, message_id),
//	   foreign key (instance_id, broadcast_id) references broadcasts on delete cascade)
const FeedSchema = "broadcasts, broadcast_messages"

// FeedConfig is what a product gives a Feed. DB, Recipients, Invalid and
// NotFound are required.
type FeedConfig struct {
	DB *pgxpool.Pool
	// Recipients is a trusted SELECT of one column, the Telegram ids that can
	// be reached now. It is never user input.
	Recipients string
	// Table is where the posts are, "broadcasts" unless a product already uses
	// that name; its columns are read as "broadcasts.…" all the same.
	Table string
	// Segmented adds what a bot with named audiences keeps on each post: the
	// columns audience, client_key (unique per instance, may be null) and
	// unknown (sends whose outcome is not known, counted apart from failed).
	// Recipients then reads "post.audience" (and any column of the post).
	Segmented bool
	// CodeName is a trusted SQL expression over "broadcasts" naming the item of
	// a code broadcast; empty for a product without them.
	CodeName string
	// Invalid and NotFound are the product's sentinel errors.
	Invalid, NotFound error
	// Wrap turns a database error into the product's; nil keeps it.
	Wrap func(op string, err error) error
	// Audit records an accepted change; nil records nothing.
	Audit func(ctx context.Context, action string, id int64, detail string)
}

// Feed keeps the broadcasts of a bot whose admins write them from Telegram or
// the panel: drafts, a queue sent one at a time, and the messages it sent so
// they can be deleted again. The recipients are read as the run goes, behind a
// cursor that moves before each send, so nobody is ever tried twice.
type Feed struct {
	c       FeedConfig
	columns string
	t       string // the table, always known as "broadcasts" in a statement
}

// NewFeed fills the defaults.
func NewFeed(c FeedConfig) *Feed {
	if c.CodeName == "" {
		c.CodeName = "''"
	}
	if c.Wrap == nil {
		c.Wrap = func(op string, err error) error {
			if err == nil {
				return nil
			}
			return fmt.Errorf("broadcast: %s: %w", op, err)
		}
	}
	if c.Audit == nil {
		c.Audit = func(context.Context, string, int64, string) {}
	}
	t := "broadcasts"
	if c.Table != "" {
		t = c.Table + " as broadcasts"
	}
	return &Feed{c: c, t: t, columns: feedColumns(c)}
}

// statusColumn reads a paused broadcast. It is stored as 'ready' with
// paused_at set, so a release that predates pausing does not send it on its
// own after a rollback.
const statusColumn = `case when status = 'ready' and paused_at is not null then 'paused' else status end`

func feedColumns(c FeedConfig) string {
	codeName, audience, unknown := c.CodeName, "''", "0"
	if c.Segmented {
		audience, unknown = "audience", "unknown"
	}
	return `id, kind, text, button_title, button_url, auto_delete_after_s, pin, parse_html,
	coalesce(src_chat_id, 0), coalesce(src_message_id, 0), coalesce(code_id, ''), ` + codeName + `,
	` + statusColumn + `, created_by, created_at, started_at, finished_at, total, sent, failed, blocked, cursor,
	delete_requested_at, limited_until, last_error, coalesce(notify_chat, 0), coalesce(notify_message, 0),
	(select count(*) from broadcast_messages m where m.broadcast_id = broadcasts.id),
	(select count(*) from broadcast_messages m where m.broadcast_id = broadcasts.id and m.deleted_at is not null),
	` + audience + `, ` + unknown
}

func scanPost(row pgx.Row) (Post, error) {
	var (
		p                 Post
		del               int
		started, finished *time.Time
		delReq, limited   *time.Time
	)
	err := row.Scan(&p.ID, &p.Kind, &p.Text, &p.ButtonTitle, &p.ButtonURL, &del, &p.Pin, &p.ParseHTML,
		&p.SrcChatID, &p.SrcMessageID, &p.CodeID, &p.CodeSlug,
		&p.Status, &p.CreatedBy, &p.CreatedAt, &started, &finished, &p.Total, &p.Sent, &p.Failed, &p.Blocked, &p.Cursor,
		&delReq, &limited, &p.LastError, &p.NotifyChat, &p.NotifyMessage, &p.Messages, &p.Deleted,
		&p.Audience, &p.Unknown)
	if err != nil {
		return Post{}, err
	}
	p.AutoDeleteAfter = time.Duration(del) * time.Second
	p.StartedAt, p.FinishedAt = orZero(started), orZero(finished)
	p.DeleteRequestedAt, p.LimitedUntil = orZero(delReq), orZero(limited)
	return p, nil
}

func orZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// fail turns "no rows" into the product's not-found.
func (f *Feed) fail(op string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("broadcast: %s: %w", op, f.c.NotFound)
	}
	return f.c.Wrap(op, err)
}

func (f *Feed) invalid(why string) error { return fmt.Errorf("%s: %w", why, f.c.Invalid) }

// CreateBroadcast queues one (or, for copy/forward, opens a draft that waits
// for the admin's message). Kind may be empty (text) and Status empty
// (queued). An admin has one open draft: a new one replaces the old.
func (f *Feed) CreateBroadcast(ctx context.Context, p Post) (Post, error) {
	if p.Kind == "" {
		p.Kind = KindText
	}
	if p.Status == "" {
		p.Status = PostQueued
	}
	if why := p.refusal(); why != "" {
		return Post{}, f.invalid(why)
	}
	tx, err := f.c.DB.Begin(ctx)
	if err != nil {
		return Post{}, f.fail("create broadcast", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if p.Draft() {
		if _, err := tx.Exec(ctx, `update `+f.t+` set status = 'cancelled', finished_at = now()
			where created_by = $1 and status in ('awaiting', 'ready') and paused_at is null`, p.CreatedBy); err != nil {
			return Post{}, f.fail("create broadcast", err)
		}
	}
	out, err := scanPost(tx.QueryRow(ctx, f.insert(), f.values(p)...))
	if err != nil {
		return Post{}, f.fail("create broadcast", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, f.fail("create broadcast", err)
	}
	f.c.Audit(ctx, "broadcast.create", out.ID, out.Kind)
	return out, nil
}

// Broadcasts lists, newest first; never nil.
func (f *Feed) Broadcasts(ctx context.Context, limit int) ([]Post, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := f.c.DB.Query(ctx, `select `+f.columns+` from `+f.t+` order by id desc limit $1`, limit)
	if err != nil {
		return nil, f.fail("list broadcasts", err)
	}
	defer rows.Close()
	out := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, f.fail("list broadcasts", err)
		}
		out = append(out, p)
	}
	return out, f.c.Wrap("list broadcasts", rows.Err())
}

// Broadcast reads one.
func (f *Feed) Broadcast(ctx context.Context, id int64) (Post, error) {
	p, err := scanPost(f.c.DB.QueryRow(ctx, `select `+f.columns+` from `+f.t+` where id = $1`, id))
	if err != nil {
		return Post{}, f.fail("read broadcast", err)
	}
	return p, nil
}

// CancelBroadcast ends one that has not finished, drafts and paused ones
// included. Messages already sent stay sent; the loop stops at its next person.
func (f *Feed) CancelBroadcast(ctx context.Context, id int64) error {
	if err := f.change(ctx, "cancel broadcast", `update `+f.t+` set status = 'cancelled', finished_at = now()
		where id = $1 and status in ('awaiting', 'ready', 'queued', 'running')`, id); err != nil {
		return err
	}
	f.c.Audit(ctx, "broadcast.cancel", id, "")
	return nil
}

// PauseBroadcast stops a queued or running one where it is.
func (f *Feed) PauseBroadcast(ctx context.Context, id int64) error {
	if err := f.change(ctx, "pause broadcast", `update `+f.t+` set status = 'ready', paused_at = now(), last_error = ''
		where id = $1 and status in ('queued', 'running')`, id); err != nil {
		return err
	}
	f.c.Audit(ctx, "broadcast.pause", id, "")
	return nil
}

// ResumeBroadcast puts a paused one back in the queue; it goes on after the
// last person it took.
func (f *Feed) ResumeBroadcast(ctx context.Context, id int64) error {
	if err := f.change(ctx, "resume broadcast", `update `+f.t+` set status = 'queued', paused_at = null, last_error = ''
		where id = $1 and status = 'ready' and paused_at is not null`, id); err != nil {
		return err
	}
	f.c.Audit(ctx, "broadcast.resume", id, "")
	return nil
}

// change runs a conditional status change; NotFound when it did not apply.
func (f *Feed) change(ctx context.Context, op, q string, id int64) error {
	tag, err := f.c.DB.Exec(ctx, q, id)
	if err != nil {
		return f.fail(op, err)
	}
	if tag.RowsAffected() == 0 {
		return f.fail(op+" "+strconv.FormatInt(id, 10), pgx.ErrNoRows)
	}
	return nil
}

func (f *Feed) insert() string {
	cols, places := `kind, text, button_title, button_url, auto_delete_after_s, pin, parse_html,
		src_chat_id, src_message_id, code_id, status, created_by`,
		`$1, $2, $3, $4, $5, $6, $7, nullif($8, 0), nullif($9, 0), nullif($10, ''), $11, $12`
	if f.c.Segmented {
		cols, places = cols+`, audience, client_key, total`, places+`, $13, nullif($14, ''), $15`
	}
	return `insert into ` + f.t + ` (` + cols + `) values (` + places + `) returning ` + f.columns
}

func (f *Feed) values(p Post) []any {
	v := []any{p.Kind, p.Text, p.ButtonTitle, p.ButtonURL, int(p.AutoDeleteAfter / time.Second), p.Pin, p.ParseHTML,
		p.SrcChatID, p.SrcMessageID, p.CodeID, p.Status, p.CreatedBy}
	if f.c.Segmented {
		v = append(v, p.Audience, p.Key, p.Total)
	}
	return v
}

// BroadcastByKey is the post a request with this key already made.
func (f *Feed) BroadcastByKey(ctx context.Context, key string) (Post, error) {
	p, err := scanPost(f.c.DB.QueryRow(ctx, `select `+f.columns+` from `+f.t+` where client_key = $1`, key))
	if err != nil {
		return Post{}, f.fail("read broadcast by key", err)
	}
	return p, nil
}
