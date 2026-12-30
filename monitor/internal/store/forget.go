package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrStillThere refuses to forget a service that has a container or answers.
var ErrStillThere = errors.New("store: the service is still there")

// StateForgotten is the last state recorded of a forgotten service.
const StateForgotten = "forgotten"

// Forget drops a central service an operator removed on purpose: its
// components, its read marks and its open alerts, which end as forgotten. Its
// history and errors stay. A container that comes back is seen again.
func (s *Store) Forget(ctx context.Context, name string, now time.Time) error {
	ids := []string{"svc:" + name, "http:" + name}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := removable(ctx, tx, ids); err != nil {
			return err
		}
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{`insert into status_changes (component,old_state,new_state,at)
				select id, state, $2, $3 from components where id = any($1)`, []any{ids, StateForgotten, now}},
			{`delete from components where id = any($1)`, []any{ids}},
			{`delete from marks where container = $1`, []any{"cb-" + name}},
			{`update alerts set resolved_at=$2, updated_at=$2, args = args || jsonb_build_object('outcome', $3::text)
				where resolved_at is null and key = any($1)`,
				[]any{[]string{"service:" + name, "restart:" + ids[0]}, now, StateForgotten}},
			{`insert into forgotten (name,at) values ($1,$2) on conflict (name) do update set at=$2`, []any{name, now}},
		} {
			if _, err := tx.Exec(ctx, stmt.sql, stmt.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: forget %q: %w", name, err)
	}
	return nil
}

// removable allows forgetting what is known and nowhere running: a container
// that exists, even stopped, would be seen again at the next look.
func removable(ctx context.Context, tx pgx.Tx, ids []string) error {
	rows, err := tx.Query(ctx, `select kind, state from components where id = any($1) for update`, ids)
	if err != nil {
		return err
	}
	type found struct{ Kind, State string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[found])
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	for _, c := range list {
		if c.State == "running" || c.Kind == "service" && c.State != "missing" {
			return ErrStillThere
		}
	}
	return nil
}

// Forgotten returns the services an operator removed.
func (s *Store) Forgotten(ctx context.Context) (map[string]bool, error) {
	names, err := query(ctx, s, "forgotten", pgx.RowTo[string], `select name from forgotten`)
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out, err
}

// Unforget watches a service again.
func (s *Store) Unforget(ctx context.Context, name string) error {
	return s.exec(ctx, "unforget", `delete from forgotten where name=$1`, name)
}
