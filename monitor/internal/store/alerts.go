package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

const alertColumns = `a.id,a.key,a.kind,a.severity,a.args,a.opened_at,a.updated_at,a.resolved_at,a.acked_by,m.until`

const alertFrom = ` from alerts a left join mutes m on m.key=a.key`

// Alert is a stored alert with the key that makes it one problem.
type Alert struct {
	Key string
	monitorv1.Alert
}

func scanAlert(r pgx.CollectableRow) (a Alert, err error) {
	var resolved, muted *time.Time
	err = r.Scan(&a.ID, &a.Key, &a.Kind, &a.Severity, &a.Args, &a.OpenedAt, &a.UpdatedAt, &resolved, &a.AckedBy, &muted)
	a.ResolvedAt, a.MutedUntil = orZero(resolved), orZero(muted)
	return a, err
}

// OpenAlerts returns the problems still open, oldest first.
func (s *Store) OpenAlerts(ctx context.Context) ([]Alert, error) {
	return query(ctx, s, "open alerts", scanAlert, `select `+alertColumns+alertFrom+` where a.resolved_at is null order by a.id`)
}

// Deliverable returns the open alerts and those that ended since a moment,
// whose messages may still need the last edit.
func (s *Store) Deliverable(ctx context.Context, since time.Time) ([]Alert, error) {
	return query(ctx, s, "deliverable alerts", scanAlert, `select `+alertColumns+alertFrom+`
		where a.resolved_at is null or (a.resolved_at >= $1 and exists (select 1 from alert_messages x where x.alert_id=a.id))
		order by a.id`, since)
}

// Alerts returns one page, newest first.
func (s *Store) Alerts(ctx context.Context, openOnly bool, limit, offset int) (monitorv1.AlertList, error) {
	out := monitorv1.AlertList{Items: []monitorv1.Alert{}}
	if err := s.pool.QueryRow(ctx, `select count(*) from alerts where not $1 or resolved_at is null`, openOnly).Scan(&out.Total); err != nil {
		return out, fmt.Errorf("store: count alerts: %w", err)
	}
	list, err := query(ctx, s, "alerts", scanAlert, `select `+alertColumns+alertFrom+`
		where not $1 or a.resolved_at is null order by a.id desc limit $2 offset $3`, openOnly, limit, offset)
	for _, a := range list {
		out.Items = append(out.Items, a.Alert)
	}
	return out, err
}

// Open records a new problem. A problem already open is left as it is.
func (s *Store) Open(ctx context.Context, key, kind string, severity monitorv1.Severity, args map[string]string, now time.Time) error {
	return s.exec(ctx, "open alert", `insert into alerts (key,kind,severity,args,opened_at,updated_at)
		values ($1,$2,$3,$4,$5,$5) on conflict (key) where resolved_at is null do nothing`, key, kind, severity, args, now)
}

// Change replaces what an alert says.
func (s *Store) Change(ctx context.Context, id int64, args map[string]string, now time.Time) error {
	return s.exec(ctx, "change alert", `update alerts set args=$2, updated_at=$3 where id=$1`, id, args, now)
}

// Close ends an alert.
func (s *Store) CloseAlert(ctx context.Context, id int64, args map[string]string, now time.Time) error {
	return s.exec(ctx, "close alert", `update alerts set args=$2, updated_at=$3, resolved_at=$3 where id=$1 and resolved_at is null`,
		id, args, now)
}

// Ack records who has seen an alert.
func (s *Store) Ack(ctx context.Context, id int64, by string, now time.Time) (Alert, error) {
	if err := s.exec(ctx, "ack", `update alerts set acked_by=$2, updated_at=$3 where id=$1`, id, by, now); err != nil {
		return Alert{}, err
	}
	return s.Alert(ctx, id)
}

// Alert returns one alert.
func (s *Store) Alert(ctx context.Context, id int64) (Alert, error) {
	list, err := query(ctx, s, "alert", scanAlert, `select `+alertColumns+alertFrom+` where a.id=$1`, id)
	if err != nil {
		return Alert{}, err
	}
	if len(list) == 0 {
		return Alert{}, fmt.Errorf("store: alert %d: %w", id, ErrNotFound)
	}
	return list[0], nil
}

// Mute silences a problem until a moment; a moment not after now lifts it.
func (s *Store) Mute(ctx context.Context, key string, until, now time.Time) error {
	if !until.After(now) {
		return s.exec(ctx, "unmute", `delete from mutes where key=$1`, key)
	}
	return s.exec(ctx, "mute", `insert into mutes (key,until) values ($1,$2) on conflict (key) do update set until=$2`, key, until)
}

// Message is what a chat was last shown about an alert.
type Message struct {
	ID    int64
	Shown string
}

// Message returns the chat's message about an alert.
func (s *Store) Message(ctx context.Context, alert, chat int64) (Message, error) {
	var m Message
	err := s.pool.QueryRow(ctx, `select message_id, shown from alert_messages where alert_id=$1 and chat_id=$2`, alert, chat).
		Scan(&m.ID, &m.Shown)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, fmt.Errorf("store: message: %w", err)
	}
	return m, nil
}

// SetMessage records what a chat now shows.
func (s *Store) SetMessage(ctx context.Context, alert, chat int64, m Message) error {
	return s.exec(ctx, "set message", `insert into alert_messages (alert_id,chat_id,message_id,shown) values ($1,$2,$3,$4)
		on conflict (alert_id,chat_id) do update set message_id=$3, shown=$4`, alert, chat, m.ID, m.Shown)
}
