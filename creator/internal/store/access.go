package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Panel admins, the append-only audit log and internal user notes (0034).

// ErrNotAllowed reports a permission change the actor may not make.
var ErrNotAllowed = errors.New("store: the actor may not make this change")

// PanelPermissions reads what a person holds now; nothing for a stranger.
func (s *Store) PanelPermissions(ctx context.Context, user string) ([]string, error) {
	perms, err := panelPermissions(ctx, s.pool, user)
	return perms, wrap("read panel access", err)
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func panelPermissions(ctx context.Context, q rowQuerier, user string) ([]string, error) {
	perms := []string{}
	err := q.QueryRow(ctx, `select permissions from panel_admins where user_id = $1 and removed_at is null`, user).Scan(&perms)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	return perms, err
}

// PanelAdmins lists the admins added from the page.
func (s *Store) PanelAdmins(ctx context.Context) ([]creatorv1.PanelAdmin, error) {
	rows, err := s.pool.Query(ctx, `
		select user_id, permissions, added_by, added_at, updated_at
		  from panel_admins where removed_at is null order by added_at, user_id`)
	if err != nil {
		return nil, wrap("list panel admins", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (creatorv1.PanelAdmin, error) {
		var a creatorv1.PanelAdmin
		return a, r.Scan(&a.User, &a.Permissions, &a.AddedBy, &a.AddedAt, &a.UpdatedAt)
	})
	return out, wrap("list panel admins", err)
}

// SetPanelAdmin changes one admin and writes the audit line in the same
// transaction. The rule that nobody moves a permission they do not hold is
// checked against the rows locked here, not against what the caller read.
func (s *Store) SetPanelAdmin(ctx context.Context, r creatorv1.PanelAdminSetRequest) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("set panel admin", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One change at a time: two admins cannot trade permissions past the rule.
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('panel_admins'))`); err != nil {
		return wrap("set panel admin", err)
	}
	old, err := panelPermissions(ctx, tx, r.User)
	if err != nil {
		return wrap("set panel admin", err)
	}
	var existed bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from panel_admins where user_id = $1 and removed_at is null)`, r.User).Scan(&existed); err != nil {
		return wrap("set panel admin", err)
	}
	if r.Remove && !existed {
		return ErrNotFound
	}
	next := []string{}
	if !r.Remove {
		next = slices.Clone(r.Permissions)
		slices.Sort(next)
		next = slices.Compact(next)
	}
	if !r.ActorOwner {
		held, err := panelPermissions(ctx, tx, r.Actor)
		if err != nil {
			return wrap("set panel admin", err)
		}
		if r.Actor == r.User || !slices.Contains(held, creatorv1.PermAdmins) || !covers(held, old, next) {
			return ErrNotAllowed
		}
	}
	if r.Remove {
		_, err = tx.Exec(ctx, `update panel_admins set permissions = '{}', removed_at = now(), updated_at = now() where user_id = $1`, r.User)
	} else {
		_, err = tx.Exec(ctx, `
			insert into panel_admins (user_id, permissions, added_by) values ($1, $2, $3)
			on conflict (user_id) do update set permissions = excluded.permissions, updated_at = now(), removed_at = null,
			       added_by = case when panel_admins.removed_at is null then panel_admins.added_by else excluded.added_by end`,
			r.User, next, r.Actor)
	}
	if err != nil {
		return wrap("set panel admin", err)
	}
	state := func(admin bool, perms []string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"admin": admin, "permissions": perms})
		return b
	}
	if err := addAudit(ctx, tx, creatorv1.PanelAuditEntry{
		Actor: r.Actor, Action: creatorv1.PanelAuditAdminsSet, Target: r.User,
		Before: state(existed, old), After: state(!r.Remove, next),
	}); err != nil {
		return wrap("set panel admin", err)
	}
	return wrap("set panel admin", tx.Commit(ctx))
}

// covers reports whether held includes every permission that differs between
// old and next.
func covers(held, old, next []string) bool {
	for _, p := range creatorv1.PanelPermissions() {
		if slices.Contains(old, p) != slices.Contains(next, p) && !slices.Contains(held, p) {
			return false
		}
	}
	return true
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func addAudit(ctx context.Context, q execer, e creatorv1.PanelAuditEntry) error {
	_, err := q.Exec(ctx, `insert into panel_audit (actor, action, target, before, after) values ($1, $2, $3, $4, $5)`,
		e.Actor, e.Action, e.Target, jsonArg(e.Before), jsonArg(e.After))
	return err
}

func jsonArg(m json.RawMessage) any {
	if len(m) == 0 {
		return nil
	}
	return string(m)
}

// AddPanelAudit appends one line to the log.
func (s *Store) AddPanelAudit(ctx context.Context, e creatorv1.PanelAuditEntry) error {
	return wrap("add audit entry", addAudit(ctx, s.pool, e))
}

// PanelAudit lists the log, newest first.
func (s *Store) PanelAudit(ctx context.Context, f creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error) {
	page := creatorv1.PanelAuditPage{Items: []creatorv1.PanelAuditEntry{}, Actions: []string{}}
	bound := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	rows, err := s.pool.Query(ctx, `
		select id, at, actor, action, target, before, after from panel_audit
		 where ($1 = '' or actor = $1) and ($2 = '' or action = $2)
		   and ($3::timestamptz is null or at >= $3) and ($4::timestamptz is null or at < $4)
		   and ($5::bigint = 0 or id < $5)
		 order by id desc limit $6`,
		f.Actor, f.Action, bound(f.From), bound(f.To), f.Before, f.Limit+1)
	if err != nil {
		return page, wrap("read audit", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (creatorv1.PanelAuditEntry, error) {
		var e creatorv1.PanelAuditEntry
		var before, after []byte
		err := r.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target, &before, &after)
		e.Before, e.After = before, after
		return e, err
	})
	if err != nil {
		return page, wrap("read audit", err)
	}
	if len(items) > f.Limit {
		items = items[:f.Limit]
		page.NextBefore = items[len(items)-1].ID
	}
	if len(items) > 0 {
		page.Items = items
	}
	// The distinct actions, walked through the (action, id) index rather than
	// read from every row.
	rows, err = s.pool.Query(ctx, `
		with recursive a as (
			(select action from panel_audit order by action limit 1)
			union all
			select (select action from panel_audit where action > a.action order by action limit 1) from a where a.action is not null
		)
		select action from a where action is not null limit 200`)
	if err != nil {
		return page, wrap("read audit actions", err)
	}
	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return page, fmt.Errorf("store: read audit actions: %w", err)
	}
	page.Actions = append(page.Actions, actions...)
	return page, nil
}

// UserNotes lists the notes on a user, newest first.
func (s *Store) UserNotes(ctx context.Context, user string) ([]creatorv1.UserNote, error) {
	rows, err := s.pool.Query(ctx, `select id, user_id, author, note, at from user_notes where user_id = $1 order by id desc limit 200`, user)
	if err != nil {
		return nil, wrap("list notes", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[creatorv1.UserNote])
	return out, wrap("list notes", err)
}

// AddUserNote appends a note and its audit line together.
func (s *Store) AddUserNote(ctx context.Context, user, author, note string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("add note", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `insert into user_notes (user_id, author, note) values ($1, $2, $3)`, user, author, note); err != nil {
		return wrap("add note", err)
	}
	after, _ := json.Marshal(map[string]string{"note": note})
	if err := addAudit(ctx, tx, creatorv1.PanelAuditEntry{Actor: author, Action: creatorv1.PanelAuditNoteAdd, Target: user, After: after}); err != nil {
		return wrap("add note", err)
	}
	return wrap("add note", tx.Commit(ctx))
}
