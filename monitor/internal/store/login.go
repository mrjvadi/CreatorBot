package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// Login alert kinds, as stored. The alert package names the same strings.
const (
	loginKind       = "login"
	loginFailedKind = "login_failed"
	// loginCollapse is the window in which repeated failures of the same
	// method, reason and account are one message with a count, so an attack
	// cannot flood the chat (LAW-MONITOR-02).
	loginCollapse = 5 * time.Minute
)

// RecordLogin stores one sign-in outcome as an alert the deliverer tells the
// chats about, then closes. A success is always its own alert. A failure
// collapses with the same method, reason and account inside the collapse
// window: the count grows and a delivered message is edited, not repeated.
func (s *Store) RecordLogin(ctx context.Context, e monitorv1.LoginEvent) error {
	args := map[string]string{
		"method": e.Method, "reason": e.Reason,
		"telegram_id": strconv.FormatInt(e.TelegramID, 10),
		"name":        e.Name, "username": e.Username, "target": e.Target,
		"count": "1",
	}
	if e.Claimed {
		args["claimed"] = "1"
	}
	if e.Outcome == monitorv1.LoginSuccess {
		key := fmt.Sprintf("%s:%d:%d:%s", loginKind, e.At.UnixNano(), e.TelegramID, e.Method)
		return s.exec(ctx, "record login", `insert into alerts (key,kind,severity,args,opened_at,updated_at)
			values ($1,$2,$3,$4,$5,$5) on conflict (key) where resolved_at is null do nothing`,
			key, loginKind, monitorv1.SeverityImportant, args, e.At)
	}
	bucket := e.At.Truncate(loginCollapse).Unix()
	key := fmt.Sprintf("%s:%s:%s:%d:%d", loginFailedKind, e.Method, e.Reason, e.TelegramID, bucket)
	// One statement: insert, or grow the count and reopen so the chats are
	// told the new count. The unique index is on open alerts only, so a
	// closed row of the same key is matched by key alone here.
	return s.exec(ctx, "record login failure", `
		insert into alerts (key,kind,severity,args,opened_at,updated_at)
		values ($1,$2,$3,$4,$5,$5)
		on conflict (key) where resolved_at is null do update set
			args = jsonb_set(alerts.args, '{count}',
				to_jsonb(coalesce((alerts.args->>'count')::bigint, 1) + 1)),
			updated_at = $5`,
		key, loginFailedKind, monitorv1.SeverityImportant, args, e.At)
}

// CloseReported ends an alert whose news every chat has been told (a sign-in
// event). The outcome word keeps its message from reading "recovered".
func (s *Store) CloseReported(ctx context.Context, id int64, now time.Time) error {
	return s.exec(ctx, "close reported", `update alerts set
		args = jsonb_set(args, '{outcome}', '"reported"'),
		resolved_at = $2, updated_at = $2
		where id = $1 and resolved_at is null`, id, now)
}

// CloseStaleLoginFailures ends failure alerts that stopped growing before
// the cutoff and were told to at least one chat. One nobody was told stays
// open in the panel: undelivered security news is not silently dropped.
func (s *Store) CloseStaleLoginFailures(ctx context.Context, cutoff, now time.Time) error {
	return s.exec(ctx, "close stale login failures", `update alerts set
		args = jsonb_set(args, '{outcome}', '"reported"'),
		resolved_at = $2, updated_at = $2
		where kind = $3 and resolved_at is null and updated_at < $1
		and exists (select 1 from alert_messages m where m.alert_id = alerts.id)`,
		cutoff, now, loginFailedKind)
}
