package store

// Coverage gaps: the times no member-bot could see a chat.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Gap is one outage of a chat's member-bot. ReturnedAt is zero while it
// lasts; Total and Done are the re-check's progress after it.
type Gap struct {
	ID                     int64
	ChatID                 int64
	ValidUntil, DetectedAt time.Time
	Members                int
	RemovedBy              int64
	RemovedByName          string
	ReturnedAt             time.Time
	RecheckedAt            time.Time
	Total, Done            int
}

// Recheck is one person to look at again after a gap.
type Recheck struct {
	Gap       int64
	Instance  string
	ChatID    int64
	UserID    int64
	WasMember bool
	Since     time.Time // when the chat was covered again: an older answer says nothing
}

// stayed joins to memberships m the time each person is paid for: the sum of
// their counted stays in that chat through that instance. $1 is now. It is a
// join, not a subquery per row, so the pass stays fast with many stays.
const stayed = `left join (
	select chat_id, user_id, instance, floor(sum(seconds))::bigint as seconds
	  from counted_stays($1) group by chat_id, user_id, instance) t
	on t.chat_id = m.chat_id and t.user_id = m.user_id and t.instance = m.instance`

// openGap is true for a chat c or m no member-bot can see now.
const openGap = `exists (select 1 from coverage_gaps g where g.chat_id = m.chat_id and g.returned_at is null)`

// Covered records that a check found the chat covered at at.
func (s *Store) Covered(ctx context.Context, campaign int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaigns set covered_seen_at = greatest(covered_seen_at, $2) where id = $1`, campaign, at)
	return wrap("covered", err)
}

// CoveredSeen is the last time a check found the campaign's chat covered.
func (s *Store) CoveredSeen(ctx context.Context, campaign int64) (time.Time, error) {
	var at *time.Time
	err := s.pool.QueryRow(ctx, `select coalesce(covered_seen_at, readiness_at) from campaigns where id = $1`, campaign).Scan(&at)
	if at == nil {
		return time.Time{}, wrap("covered seen", err)
	}
	return *at, wrap("covered seen", err)
}

// OpenGap starts a chat's gap from an estimate of the loss, once: opened is
// false when one is open already. What was recorded as joining after
// validUntil, before the loss was noticed, counts for nothing.
func (s *Store) OpenGap(ctx context.Context, chat int64, validUntil, now time.Time) (opened bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, wrap("open gap", err)
	}
	defer tx.Rollback(ctx)
	// A join the member-bot itself saw before now proves it was still there.
	if err := tx.QueryRow(ctx, `
		select greatest($2::timestamptz, max(joined_at)) from memberships
		 where chat_id = $1 and join_exact and joined_at <= $3`, chat, validUntil, now).Scan(&validUntil); err != nil {
		return false, wrap("open gap", err)
	}
	if opened, err = openGapAt(ctx, tx, chat, validUntil, now); err != nil {
		return false, wrap("open gap", err)
	}
	return opened, wrap("open gap", tx.Commit(ctx))
}

func openGapAt(ctx context.Context, tx pgx.Tx, chat int64, validUntil, now time.Time) (bool, error) {
	// Gaps never overlap, so that no time is taken off a stay twice: an
	// estimate older than the last return starts at it.
	if err := tx.QueryRow(ctx, `select greatest($2::timestamptz, max(returned_at)) from coverage_gaps where chat_id = $1`,
		chat, validUntil).Scan(&validUntil); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		insert into coverage_gaps (chat_id, valid_until, detected_at, members)
		select $1, $2, $3, (select count(distinct user_id) from memberships
		                     where chat_id = $1 and void_reason = '' and joined_at <= $2 and (left_at is null or left_at > $2))
		on conflict (chat_id) where returned_at is null do nothing`, chat, validUntil, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, voidAfter(ctx, tx, chat, validUntil)
}

// voidAfter marks what was recorded after the chat could no longer be seen.
func voidAfter(ctx context.Context, tx pgx.Tx, chat int64, validUntil time.Time) error {
	if _, err := tx.Exec(ctx, `
		update memberships set void_reason = 'outage'
		 where chat_id = $1 and joined_at > $2 and paid_minor = 0 and void_reason = ''`, chat, validUntil); err != nil {
		return err
	}
	// later stays of people who first joined before
	_, err := tx.Exec(ctx, `
		update membership_stays set void_reason = 'outage'
		 where chat_id = $1 and joined_at > $2 and void_reason = ''`, chat, validUntil)
	return err
}

// countAfterAll takes the outage mark off what turns out to have been seen
// when a gap's start moves from after from to until. Only what joined in
// between was voided by this gap: what an earlier gap voided stays void.
//
// One person at a time, oldest join first: each row taking the mark off takes a
// place under the campaign's caps (the memberships_cap trigger), so who joined
// first keeps it. A stay is counted again only when its membership is.
func countAfterAll(ctx context.Context, tx pgx.Tx, chat, gap int64, from, until time.Time) error {
	const seen = ` m.chat_id = $1 and m.void_reason = 'outage' and m.joined_at > $3 and m.joined_at <= $4
		and not exists (select 1 from coverage_gaps g where g.chat_id = $1 and g.id <> $2
		                 and m.joined_at > g.valid_until and (g.returned_at is null or m.joined_at < g.returned_at))`
	rows, err := tx.Query(ctx, `select m.instance, m.user_id from memberships m where`+seen+` order by m.joined_at, m.user_id, m.instance`, chat, gap, from, until)
	if err != nil {
		return err
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		Instance string
		User     int64
	}])
	if err != nil {
		return err
	}
	if len(people) == 0 {
		return nil
	}
	// The caps count the run once here, not once for every row (cap_join).
	if _, err := tx.Exec(ctx, `select set_config('ads.restore_count',
		coalesce((select run_members(chat_id, run_from, null)::text from campaigns where chat_id = $1 and kind = 'join' for update), ''), true)`, chat); err != nil {
		return err
	}
	// one round trip; the rows are still updated in this order
	batch := &pgx.Batch{}
	for _, p := range people {
		batch.Queue(`update memberships set void_reason = '' where instance = $1 and chat_id = $2 and user_id = $3`, p.Instance, chat, p.User)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `select set_config('ads.restore_count', '', true), end_full_run($1)`, chat); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		update membership_stays m set void_reason = '' where`+seen+`
		   and exists (select 1 from memberships o where o.instance = m.instance and o.chat_id = m.chat_id
		                and o.user_id = m.user_id and o.void_reason = '')`, chat, gap, from, until)
	return err
}

// Lost applies the member service's word that a chat stopped being covered at
// at. The word may arrive late, after the sweep opened the gap from its own
// estimate (the event's time then replaces it) or after the bot came back.
// opened is true when this starts a gap. A chat never seen covered has none.
func (s *Store) Lost(ctx context.Context, chat int64, at, now time.Time, by int64, byName string) (opened bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, wrap("lost", err)
	}
	defer tx.Rollback(ctx)
	var (
		id              int64
		until, detected time.Time
	)
	err = tx.QueryRow(ctx, `
		select id, valid_until, detected_at from coverage_gaps
		 where chat_id = $1 and (returned_at is null or returned_at >= $2)
		 order by id limit 1 for update`, chat, at).Scan(&id, &until, &detected)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var seen bool
		if err := tx.QueryRow(ctx, `
			select exists (select 1 from campaigns where chat_id = $1 and (covered_seen_at is not null or readiness = 'covered'))`, chat).Scan(&seen); err != nil || !seen {
			return false, wrap("lost", err)
		}
		if opened, err = openGapAt(ctx, tx, chat, at, now); err != nil {
			return false, wrap("lost", err)
		}
		if _, err := tx.Exec(ctx, `update coverage_gaps set removed_by = $2, removed_by_name = $3, exact = true where chat_id = $1 and returned_at is null`, chat, by, byName); err != nil {
			return false, wrap("lost", err)
		}
		return opened, wrap("lost", tx.Commit(ctx))
	case err != nil:
		return false, wrap("lost", err)
	case at.After(detected):
		return false, nil // a later loss than this gap: its return was never heard
	}
	if _, err := tx.Exec(ctx, `
		update coverage_gaps set valid_until = $2, exact = true,
		       removed_by = case when $3::bigint <> 0 then $3 else removed_by end,
		       removed_by_name = case when $3::bigint <> 0 then $4 else removed_by_name end
		 where id = $1`, id, at, by, byName); err != nil {
		return false, wrap("lost", err)
	}
	if at.After(until) {
		err = countAfterAll(ctx, tx, chat, id, until, at)
	} else if at.Before(until) {
		err = voidAfter(ctx, tx, chat, at)
	}
	if err != nil {
		return false, wrap("lost", err)
	}
	return false, wrap("lost", tx.Commit(ctx))
}

// ProvenSeen takes a report the member-bot made about the chat at at as proof
// that it was there: a gap dated earlier than that by estimate is moved to it.
// A gap dated by the member-bot's own word of the loss stands.
func (s *Store) ProvenSeen(ctx context.Context, chat int64, at time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("proven seen", err)
	}
	defer tx.Rollback(ctx)
	var (
		id    int64
		until time.Time
	)
	err = tx.QueryRow(ctx, `
		select id, valid_until from coverage_gaps
		 where chat_id = $1 and not exact and valid_until < $2 and $2 < detected_at and (returned_at is null or $2 < returned_at)
		 order by id limit 1 for update`, chat, at).Scan(&id, &until)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return wrap("proven seen", err)
	}
	if _, err := tx.Exec(ctx, `update coverage_gaps set valid_until = $2 where id = $1`, id, at); err != nil {
		return wrap("proven seen", err)
	}
	if err := countAfterAll(ctx, tx, chat, id, until, at); err != nil {
		return wrap("proven seen", err)
	}
	return wrap("proven seen", tx.Commit(ctx))
}

// Returned applies the member service's word that a chat was covered again at
// at: an open gap ends then, and one the sweep closed later than that is
// brought back to it.
func (s *Store) Returned(ctx context.Context, chat int64, at time.Time) error {
	if _, err := s.pool.Exec(ctx, `
		update coverage_gaps set returned_at = $2 where chat_id = $1 and valid_until < $2 and returned_at > $2`, chat, at); err != nil {
		return wrap("returned", err)
	}
	return s.CloseGap(ctx, chat, at)
}

// CloseGap records that a member-bot is back and queues the re-check.
func (s *Store) CloseGap(ctx context.Context, chat int64, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("close gap", err)
	}
	defer tx.Rollback(ctx)
	var (
		id    int64
		until time.Time
	)
	err = tx.QueryRow(ctx, `update coverage_gaps set returned_at = $2 where chat_id = $1 and returned_at is null and valid_until < $2 returning id, valid_until`, chat, now).Scan(&id, &until)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return wrap("close gap", err)
	}
	tag, err := tx.Exec(ctx, `
		insert into coverage_rechecks (gap_id, instance, chat_id, user_id, was_member)
		select $1::bigint, instance, chat_id, user_id, true from memberships
		 where chat_id = $2 and void_reason = '' and joined_at <= $3 and (left_at is null or left_at > $3)
		union all
		select $1::bigint, instance, chat_id, user_id, false from (
		    -- shown the button by a bot and not a member then: the bot that
		    -- showed it first, and only a person counted nowhere
		    select distinct on (user_id) instance, chat_id, user_id from memberships m
		     where chat_id = $2 and ((joined_at is null and left_at is null) or void_reason = 'outage')
		       and not exists (select 1 from memberships o where o.chat_id = m.chat_id and o.user_id = m.user_id
		                        and o.joined_at is not null and o.void_reason <> 'outage')
		     order by user_id, first_seen, instance
		) shown`, id, chat, until)
	if err != nil {
		return wrap("close gap", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := tx.Exec(ctx, `update coverage_gaps set rechecked_at = $2 where id = $1`, id, now); err != nil {
			return wrap("close gap", err)
		}
	}
	return wrap("close gap", tx.Commit(ctx))
}

// DueRechecks lists people to check, in chats a member-bot can see, the ones
// tried longest ago first.
func (s *Store) DueRechecks(ctx context.Context, limit int) ([]Recheck, error) {
	rows, err := s.pool.Query(ctx, `
		select m.gap_id, m.instance, m.chat_id, m.user_id, m.was_member, coalesce(r.returned_at, r.detected_at)
		  from coverage_rechecks m join coverage_gaps r on r.id = m.gap_id
		 where m.done_at is null and not `+openGap+`
		 order by m.tried_at nulls first, m.gap_id, m.user_id limit $1`, limit)
	if err != nil {
		return nil, wrap("due rechecks", err)
	}
	defer rows.Close()
	var out []Recheck
	for rows.Next() {
		var r Recheck
		if err := rows.Scan(&r.Gap, &r.Instance, &r.ChatID, &r.UserID, &r.WasMember, &r.Since); err != nil {
			return nil, wrap("due rechecks", err)
		}
		out = append(out, r)
	}
	return out, wrap("due rechecks", rows.Err())
}

// RecheckTried puts a person the member service could not tell about at the
// back of the queue.
func (s *Store) RecheckTried(ctx context.Context, r Recheck, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update coverage_rechecks set tried_at = $4 where gap_id = $1 and instance = $2 and user_id = $3`, r.Gap, r.Instance, r.UserID, at)
	return wrap("recheck tried", err)
}

// ApplyRecheck records what the check asked at asked found. Someone who was
// inside and no longer is left during the gap, at a time nobody knows: the
// stay ends at valid_until, unless the member-bot saw the leave itself.
// Someone recorded as having left since the loss, before we asked, and inside
// now came back: a stay of its own starts. Someone who had only been shown the
// button and is inside now counts from now, marked "recheck".
func (s *Store) ApplyRecheck(ctx context.Context, r Recheck, in bool, asked, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("apply recheck", err)
	}
	defer tx.Rollback(ctx)
	// One order of locks, or this deadlocks with countAfterAll: the gap, the
	// person, the campaign, the memberships. Without the campaign here, the
	// update below would hold its row and then ask for the campaign (cap_join)
	// while countAfterAll holds the campaign and asks for the row.
	if _, err := tx.Exec(ctx, `select 1 from coverage_gaps where id = $1 for update`, r.Gap); err != nil {
		return wrap("apply recheck", err)
	}
	// Takes the lock on (chat, user) shared with every other way of counting.
	elsewhere, err := countedElsewhere(ctx, tx, r.Instance, r.ChatID, r.UserID)
	if err != nil {
		return wrap("apply recheck", err)
	}
	if _, err := tx.Exec(ctx, `select 1 from campaigns where chat_id = $1 and kind = 'join' for update`, r.ChatID); err != nil {
		return wrap("apply recheck", err)
	}
	switch {
	case r.WasMember && !in:
		_, err = tx.Exec(ctx, `
			update memberships m set left_at = g.valid_until, left_exact = false from coverage_gaps g
			 where g.id = $1 and m.instance = $2 and m.chat_id = $3 and m.user_id = $4 and m.joined_at <= g.valid_until
			   and (m.left_at is null or (m.left_at > g.valid_until and not m.left_exact))`,
			r.Gap, r.Instance, r.ChatID, r.UserID)
	case r.WasMember && in:
		_, err = tx.Exec(ctx, `
			update memberships m set left_at = null, left_exact = false, last_seen = $5 from coverage_gaps g
			 where g.id = $1 and m.instance = $2 and m.chat_id = $3 and m.user_id = $4
			   and m.left_at > g.valid_until and m.left_at < $6`,
			r.Gap, r.Instance, r.ChatID, r.UserID, now, asked)
	case !r.WasMember && in && !elsewhere:
		_, err = tx.Exec(ctx, `
			update memberships set joined_at = $4, clicked_at = $4, last_seen = $4, left_at = null, link = 'recheck',
			       join_exact = false, void_reason = ''
			 where instance = $1 and chat_id = $2 and user_id = $3 and (joined_at is null or void_reason = 'outage')`,
			r.Instance, r.ChatID, r.UserID, now)
	}
	if err != nil {
		return wrap("apply recheck", err)
	}
	if _, err := tx.Exec(ctx, `update coverage_rechecks set done_at = $4, tried_at = $4 where gap_id = $1 and instance = $2 and user_id = $3`, r.Gap, r.Instance, r.UserID, now); err != nil {
		return wrap("apply recheck", err)
	}
	if _, err := tx.Exec(ctx, `
		update coverage_gaps set rechecked_at = $2
		 where id = $1 and rechecked_at is null and not exists (select 1 from coverage_rechecks where gap_id = $1 and done_at is null)`, r.Gap, now); err != nil {
		return wrap("apply recheck", err)
	}
	return wrap("apply recheck", tx.Commit(ctx))
}

// InGap reports whether at falls in a time the chat could not be seen.
func (s *Store) InGap(ctx context.Context, chat int64, at time.Time) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		select exists (select 1 from coverage_gaps where chat_id = $1 and $2 > valid_until and (returned_at is null or $2 < returned_at))`, chat, at).Scan(&ok)
	return ok, wrap("in gap", err)
}

// Gaps lists a chat's gaps, newest first.
func (s *Store) Gaps(ctx context.Context, chat int64) ([]Gap, error) {
	rows, err := s.pool.Query(ctx, `
		select g.id, g.chat_id, g.valid_until, g.detected_at, g.members, g.removed_by, g.removed_by_name, g.returned_at, g.rechecked_at,
		       (select count(*) from coverage_rechecks r where r.gap_id = g.id),
		       (select count(*) from coverage_rechecks r where r.gap_id = g.id and r.done_at is not null)
		  from coverage_gaps g where g.chat_id = $1 order by g.id desc`, chat)
	if err != nil {
		return nil, wrap("gaps", err)
	}
	defer rows.Close()
	out := []Gap{}
	for rows.Next() {
		var (
			g                   Gap
			returned, rechecked *time.Time
		)
		if err := rows.Scan(&g.ID, &g.ChatID, &g.ValidUntil, &g.DetectedAt, &g.Members, &g.RemovedBy, &g.RemovedByName, &returned, &rechecked, &g.Total, &g.Done); err != nil {
			return nil, wrap("gaps", err)
		}
		if returned != nil {
			g.ReturnedAt = *returned
		}
		if rechecked != nil {
			g.RecheckedAt = *rechecked
		}
		out = append(out, g)
	}
	return out, wrap("gaps", rows.Err())
}

// Seen remembers that a bot showed someone the button and they were not a
// member: what the re-check after a gap goes by.
func (s *Store) Seen(ctx context.Context, instance string, chat, user int64, kind string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into memberships (instance, chat_id, user_id, kind, first_seen)
		values ($1, $2, $3, $4, $5) on conflict do nothing`, instance, chat, user, kind, at)
	return wrap("seen", err)
}
