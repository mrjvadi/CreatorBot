package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/fingerprint"
)

// EventExit is the kind of a group for a container that ended on its own,
// beside the agent's error and panic.
const EventExit = "exit"

// samplesKept is how many examples a group keeps.
const samplesKept = 5

// Marks returns how far each container of a server has been recorded.
func (s *Store) Marks(ctx context.Context, server string) (map[string]time.Time, error) {
	type row struct {
		Container string
		Mark      time.Time
	}
	rows, err := query(ctx, s, "marks", pgx.RowToStructByPos[row], `select container, mark from marks where server=$1`, server)
	out := map[string]time.Time{}
	for _, r := range rows {
		out[r.Container] = r.Mark.UTC()
	}
	return out, err
}

// Container is one observed container with the component it belongs to.
type Container struct {
	Component, Source string
	monitorv1.Container
}

// Ingest records what one observation says of a server's containers: their
// restarts, their errors and how far they were read, all or nothing. An event
// at or before the recorded mark was counted already, so the same reply
// applied twice counts once.
func (s *Store) Ingest(ctx context.Context, server string, now time.Time, containers []Container) error {
	slices.SortFunc(containers, func(a, b Container) int { return strings.Compare(a.Component, b.Component) })
	return s.tx(ctx, "ingest", func(tx pgx.Tx) error {
		for _, c := range containers {
			if err := ingest(ctx, tx, server, now, c); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `delete from restarts where at < $1`, now.Add(-time.Hour))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `delete from error_buckets where minute < $1`, now.Add(-3*time.Hour))
		return err
	})
}

func ingest(ctx context.Context, tx pgx.Tx, server string, now time.Time, c Container) error {
	var mark time.Time
	err := tx.QueryRow(ctx, `select mark from marks where server=$1 and container=$2 for update`, server, c.Name).Scan(&mark)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	for _, e := range c.Events {
		if !e.Last.After(mark) {
			continue
		}
		if err := addEvent(ctx, tx, now, c, e); err != nil {
			return err
		}
	}
	if !c.Mark.IsZero() {
		if _, err := tx.Exec(ctx, `insert into marks (server,container,mark) values ($1,$2,$3)
			on conflict (server,container) do update set mark = greatest(marks.mark, $3)`, server, c.Name, c.Mark); err != nil {
			return err
		}
	}
	return countRestarts(ctx, tx, now, c)
}

// countRestarts notes a restart when the engine's count grew or the container
// started again, which is how the agent's own restarts show.
func countRestarts(ctx context.Context, tx pgx.Tx, now time.Time, c Container) error {
	var count int
	var started *time.Time
	err := tx.QueryRow(ctx, `select restarts, started_at from components where id=$1 for update`, c.Component).Scan(&count, &started)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	n := 0
	if started != nil {
		n = max(c.Restarts-count, 0)
		if n == 0 && c.StartedAt.Sub(*started) > time.Second {
			n = 1
		}
	}
	// The engine starts a container again only when it ended on its own, so
	// each such restart is a failure even when nothing was logged.
	if d := c.Restarts - count; started != nil && d > 0 {
		if err := addEvent(ctx, tx, now, c, monitorv1.LogEvent{
			Kind: EventExit, Message: "the container exited and the engine restarted it",
			Count: d, First: now, Last: now,
		}); err != nil {
			return err
		}
	}
	if n > 0 {
		if _, err := tx.Exec(ctx, `insert into restarts (component,at,n) values ($1,$2,$3)`, c.Component, now, n); err != nil {
			return err
		}
	}
	if c.StartedAt.IsZero() {
		return nil
	}
	_, err = tx.Exec(ctx, `update components set restarts=$2, started_at=$3 where id=$1`, c.Component, c.Restarts, c.StartedAt)
	return err
}

// addEvent counts an event into its group. A resolved group that happens
// again is opened again.
func addEvent(ctx context.Context, tx pgx.Tx, now time.Time, c Container, e monitorv1.LogEvent) error {
	var id int64
	err := tx.QueryRow(ctx, `insert into error_groups as g
		(fingerprint,source,kind,message,error,code,count,first_at,last_at,opened_at,versions)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, case when $11::text='' then '{}'::text[] else array[$11::text] end)
		on conflict (fingerprint) do update set
			count = g.count + excluded.count,
			last_at = greatest(g.last_at, excluded.last_at),
			reopened = g.reopened + case when g.resolved_at < excluded.last_at then 1 else 0 end,
			opened_at = case when g.resolved_at < excluded.last_at then excluded.opened_at else g.opened_at end,
			resolved_at = case when g.resolved_at < excluded.last_at then null else g.resolved_at end,
			versions = case when g.versions @> excluded.versions then g.versions else g.versions || excluded.versions end
		returning id`,
		fingerprint.Of(c.Source, e.Kind, e.Message, e.Error, e.Code), c.Source, e.Kind, e.Message, e.Error, e.Code,
		e.Count, e.First, e.Last, now, c.Version).Scan(&id)
	if err != nil {
		return err
	}
	batch := &pgx.Batch{}
	batch.Queue(`insert into error_sources as s (group_id,component,count) values ($1,$2,$3)
		on conflict (group_id,component) do update set count = s.count + $3`, id, c.Component, e.Count)
	batch.Queue(`insert into error_buckets as b (group_id,minute,n) values ($1,date_trunc('minute',$2::timestamptz),$3)
		on conflict (group_id,minute) do update set n = b.n + $3`, id, e.Last, e.Count)
	batch.Queue(`insert into error_samples (group_id,at,component,version,error,stack) values ($1,$2,$3,$4,$5,$6)`,
		id, e.Last, c.Component, c.Version, e.Error, e.Stack)
	batch.Queue(`delete from error_samples where group_id=$1 and id not in
		(select id from error_samples where group_id=$1 order by id desc limit $2)`, id, samplesKept)
	return tx.SendBatch(ctx, batch).Close()
}
