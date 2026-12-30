// Package auditlog is who did what to what: the append-only `audit_log` table
// (instance_id, id identity, at, actor, action, target, detail) and the panel
// route that lists it. The product's migration makes the table, with
// Row-Level Security and no update or delete grant.
package auditlog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Entry is one line of the log.
type Entry struct {
	ID     int64  `json:"id"`
	At     string `json:"at"` // UTC, 2006-01-02T15:04:05Z
	Actor  int64  `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	// Detail is a map[string]any, or a string in a text log.
	Detail any `json:"detail"`
}

// Log is one tenant's audit log.
type Log struct {
	Pool *pgxpool.Pool
	// TextDetail: the detail column is text, not jsonb.
	TextDetail bool
}

// Append writes one line. detail must never hold a secret. In a text log it
// is a string (nil: empty), otherwise a map (nil: empty).
func (l Log) Append(ctx context.Context, actor int64, action, target string, detail any) error {
	return l.AppendIn(ctx, l.Pool, actor, action, target, detail)
}

// AppendIn is Append on a caller's transaction, so the line and the change it
// records happen together.
func (l Log) AppendIn(ctx context.Context, q pgstore.Execer, actor int64, action, target string, detail any) error {
	value, err := l.column(detail)
	if err != nil {
		return pgstore.Wrap("audit", err)
	}
	_, err = q.Exec(ctx, `insert into audit_log (actor, action, target, detail) values ($1, $2, $3, $4)`,
		actor, action, target, value)
	return pgstore.Wrap("audit", err)
}

func (l Log) column(detail any) (any, error) {
	if l.TextDetail {
		if detail == nil {
			return "", nil
		}
		s, ok := detail.(string)
		if !ok {
			return nil, fmt.Errorf("%w: a text log takes a string detail", pgstore.ErrInvalid)
		}
		return s, nil
	}
	if detail == nil {
		detail = map[string]any{}
	}
	return json.Marshal(detail)
}

// List returns the newest entries first. before (an entry id; 0: from the top)
// pages backwards.
func (l Log) List(ctx context.Context, limit int, before int64) ([]Entry, error) {
	rows, err := l.Pool.Query(ctx, `select id, to_char(at at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), actor, action, target, detail::text
		from audit_log where ($2::bigint = 0 or id < $2) order by id desc limit $1`, limit, before)
	if err != nil {
		return nil, pgstore.Wrap("audit log", err)
	}
	out, err := pgx.CollectRows(rows, l.scan)
	return panelapi.List(out), pgstore.Wrap("audit log", err)
}

func (l Log) scan(row pgx.CollectableRow) (Entry, error) {
	var e Entry
	var raw string
	if err := row.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target, &raw); err != nil {
		return e, err
	}
	if l.TextDetail {
		e.Detail = raw
		return e, nil
	}
	detail := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &detail); err != nil || detail == nil {
		detail = map[string]any{}
	}
	e.Detail = detail
	return e, nil
}

// Page is how many lines the list route answers with.
type Page struct{ Default, Max int }

// Handler serves GET …?limit=&before= as {"items": [...]}. The caller has
// already checked the permission; fail answers a store error.
func (l Log) Handler(p Page, fail func(http.ResponseWriter, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := p.Default
		if n, ok := panelapi.PositiveInt(r.URL.Query().Get("limit")); ok {
			limit = int(min(n, int64(p.Max)))
		}
		before, _ := panelapi.PositiveInt(r.URL.Query().Get("before"))
		items, err := l.List(r.Context(), limit, max(before, 0))
		if err != nil {
			fail(w, err)
			return
		}
		panelapi.Reply(w, http.StatusOK, map[string]any{"items": items})
	}
}
