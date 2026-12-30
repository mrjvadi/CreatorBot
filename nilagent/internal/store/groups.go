package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/settings"
)

// Group is a group chat the bot is or was in.
type Group struct {
	ID       int64
	Title    string
	Username string
	State    string
	Present  bool
	Settings settings.Group
	Adapted  *settings.Adapted
	JoinedAt time.Time
	LastSeen time.Time
	Told     bool // the owner heard that the bot joined
	Answers  int64
	Today    int
}

const groupColumns = `id, title, username, state, present, settings, adapted, joined_at, last_seen, told, answers,
	case when day = $1::date then day_count else 0 end`

func scanGroup(row pgx.CollectableRow) (Group, error) {
	g := Group{Settings: settings.DefaultGroup()}
	var doc, adapted []byte
	err := row.Scan(&g.ID, &g.Title, &g.Username, &g.State, &g.Present, &doc, &adapted, &g.JoinedAt, &g.LastSeen, &g.Told, &g.Answers, &g.Today)
	if err != nil {
		return g, err
	}
	// Fields added later keep their default.
	if err := json.Unmarshal(doc, &g.Settings); err != nil {
		return g, fmt.Errorf("group settings: %w", err)
	}
	if adapted != nil {
		g.Adapted = &settings.Adapted{}
		err = json.Unmarshal(adapted, g.Adapted)
	}
	return g, err
}

// SeeGroup records that the bot is in a group and returns its row. today is the
// day whose count is wanted.
func (s *Store) SeeGroup(ctx context.Context, id int64, title, username, today string, now time.Time) (Group, error) {
	err := s.exec(ctx, "see group", `
		insert into groups (id, title, username, joined_at, last_seen) values ($1, $2, $3, $4, $4)
		on conflict (id) do update set title = excluded.title, username = excluded.username, present = true, last_seen = excluded.last_seen`,
		id, title, username, now)
	if err != nil {
		return Group{}, err
	}
	return s.Group(ctx, id, today)
}

// Group reads one group.
func (s *Store) Group(ctx context.Context, id int64, today string) (Group, error) {
	got, err := query(ctx, s, "group", scanGroup, `select `+groupColumns+` from groups where id = $2`, today, id)
	if err != nil {
		return Group{}, err
	}
	if len(got) == 0 {
		return Group{}, ErrNotFound
	}
	return got[0], nil
}

// Groups lists groups, the last active first.
func (s *Store) Groups(ctx context.Context, today string, limit, offset int) ([]Group, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from groups`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: groups: %w", err)
	}
	list, err := query(ctx, s, "groups", scanGroup, `select `+groupColumns+` from groups order by last_seen desc, id limit $2 offset $3`,
		today, limit, offset)
	return list, total, err
}

// LeftGroup marks that the bot is no longer in the group.
func (s *Store) LeftGroup(ctx context.Context, id int64) error {
	return s.exec(ctx, "left group", `update groups set present = false where id = $1`, id)
}

// ToldOwner marks the join as told, and reports whether this call did it.
func (s *Store) ToldOwner(ctx context.Context, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update groups set told = true where id = $1 and not told`, id)
	if err != nil {
		return false, fmt.Errorf("store: told: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// SaveGroup stores the state and settings of a group.
func (s *Store) SaveGroup(ctx context.Context, id int64, state string, set settings.Group) error {
	doc, err := json.Marshal(set)
	if err != nil {
		return fmt.Errorf("store: group: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `update groups set state = $2, settings = $3 where id = $1`, id, state, doc)
	if err != nil {
		return fmt.Errorf("store: group: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdapted stores what was learned about a group's talk; nil forgets it.
func (s *Store) SetAdapted(ctx context.Context, id int64, a *settings.Adapted) error {
	var doc []byte
	if a != nil {
		var err error
		if doc, err = json.Marshal(a); err != nil {
			return fmt.Errorf("store: adapted: %w", err)
		}
	}
	return s.exec(ctx, "adapted", `update groups set adapted = $2 where id = $1`, id, doc)
}

// DeleteGroup forgets a group, its settings and its talk.
func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	for _, sql := range []string{
		`delete from muse_ambient where chat_id = $1`, `delete from turns where chat_id = $1`, `delete from summaries where chat_id = $1`,
		`delete from group_usage where group_id = $1`, `delete from requests where chat_id = $1`,
		`delete from groups where id = $1`,
	} {
		if err := s.exec(ctx, "delete group", sql, id); err != nil {
			return err
		}
	}
	return nil
}

// MoveGroup follows a group that became a supergroup with a new id.
func (s *Store) MoveGroup(ctx context.Context, from, to int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: move group: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, step := range []struct {
		sql  string
		args []any
	}{
		// The new chat may already have a fresh row; the old one has the data.
		{`delete from groups where id = $2 and exists (select 1 from groups where id = $1)`, []any{from, to}},
		{`update groups set id = $2 where id = $1`, []any{from, to}},
		{`delete from group_usage where group_id = $1`, []any{to}},
		{`update group_usage set group_id = $2 where group_id = $1`, []any{from, to}},
		{`delete from summaries where chat_id = $1`, []any{to}},
		{`update muse_ambient set chat_id = $2 where chat_id = $1`, []any{from, to}},
		{`update turns set chat_id = $2 where chat_id = $1`, []any{from, to}},
		{`update summaries set chat_id = $2 where chat_id = $1`, []any{from, to}},
		{`update runs set chat_id = $2 where chat_id = $1`, []any{from, to}},
		{`delete from requests where chat_id = $1`, []any{to}},
		{`update requests set chat_id = $2 where chat_id = $1`, []any{from, to}},
	} {
		if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
			return fmt.Errorf("store: move group: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// SpendGroup counts one answer against the group's and the person's day, and
// reports whether both still had room. A limit of 0 is none.
func (s *Store) SpendGroup(ctx context.Context, group, user int64, today string, limit, personLimit, totalLimit int) (bool, error) {
	return s.SpendGroupWithWindow(ctx, group, user, today, limit, personLimit, totalLimit, 0, time.Time{})
}

// SpendGroupWithWindow commits the per-user five-hour quota only when all
// existing group quotas also admit the question.
func (s *Store) SpendGroupWithWindow(ctx context.Context, group, user int64, today string, limit, personLimit, totalLimit, windowLimit int, now time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("store: spend group: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := spendWindow(ctx, tx, user, windowLimit, now); err != nil {
		return false, err
	}

	tag, err := tx.Exec(ctx, `
		update groups set day = $2::date, day_count = case when day = $2::date then day_count + 1 else 1 end, answers = answers + 1
		where id = $1 and ($3::bigint = 0 or day is distinct from $2::date or day_count < $3::bigint)`, group, today, limit)
	if err != nil || tag.RowsAffected() == 0 {
		return false, wrapped("spend group", err)
	}
	tag, err = tx.Exec(ctx, `
		insert into group_usage (group_id, user_id, day, day_count) values ($1, $2, $3::date, 1)
		on conflict (group_id, user_id) do update set day = excluded.day,
			day_count = case when group_usage.day = excluded.day then group_usage.day_count + 1 else 1 end
		where $4::bigint = 0 or group_usage.day <> excluded.day or group_usage.day_count < $4::bigint`, group, user, today, personLimit)
	if err != nil || tag.RowsAffected() == 0 {
		return false, wrapped("spend member", err)
	}
	// The last is the sum of all groups, so that adding the bot to many of them
	// does not add to what one day can cost.
	tag, err = tx.Exec(ctx, `
		insert into group_total (day, count) values ($1::date, 1)
		on conflict (day) do update set count = group_total.count + 1 where $2::bigint = 0 or group_total.count < $2::bigint`, today, totalLimit)
	if err != nil || tag.RowsAffected() == 0 {
		return false, wrapped("spend all groups", err)
	}
	return true, tx.Commit(ctx)
}

func wrapped(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("store: %s: %w", what, err)
}

// DueForAdapting lists groups that learn their talk and were not looked at in a
// day.
func (s *Store) DueForAdapting(ctx context.Context, now time.Time) ([]Group, error) {
	return query(ctx, s, "due groups", scanGroup, `
		select `+groupColumns+` from groups g
		where present and coalesce((settings->>'adapt')::boolean, true)
		  and coalesce((adapted->>'updated_at')::timestamptz, 'epoch') < $2
		  and exists (select 1 from turns t where t.chat_id = g.id and t.created_at > $2)
		order by g.id limit 20`, now.Format("2006-01-02"), now.Add(-24*time.Hour))
}

// GroupSaid is the last things members said to the bot in a group.
func (s *Store) GroupSaid(ctx context.Context, group int64, limit int) ([]string, error) {
	return query(ctx, s, "group talk", pgx.RowTo[string], `
		select content from turns where chat_id = $1 and role = 'user' order by id desc limit $2`, group, limit)
}
