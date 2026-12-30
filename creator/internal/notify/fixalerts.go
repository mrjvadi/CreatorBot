package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// Operator alerts for automatic fixes (UPGRADE-CHOICE.md R12): a fix that did
// not take on a bot paused its rollout, and somebody has to look. One alert per
// failed bot, claimed in fix_alerts before it is sent.

// FixFailure is a bot an automatic fix failed on.
type FixFailure struct {
	Item, Product, Version, Bot, Reason string
}

// FixAlertStore is the claim table plus the query for what is due.
type FixAlertStore interface {
	Due(ctx context.Context, now time.Time) ([]FixFailure, error)
	Claim(ctx context.Context, item string, now time.Time) (bool, error)
	Release(ctx context.Context, item string) error
	Sent(ctx context.Context, item string, now time.Time) error
	GiveUp(ctx context.Context, item string, now time.Time) error
}

// FixAlertPG is the Postgres FixAlertStore.
type FixAlertPG struct{ Pool *pgxpool.Pool }

var _ FixAlertStore = FixAlertPG{}

// fixAlertStale is when an unfinished claim may be taken over.
const fixAlertStale = 15 * time.Minute

func (s FixAlertPG) Due(ctx context.Context, now time.Time) ([]FixFailure, error) {
	rows, err := s.Pool.Query(ctx, `
		select ri.id, p.title, v.version, coalesce(nullif(i.username, ''), i.title), coalesce(ri.reason, '')
		  from rollout_items ri
		  join rollouts r on r.id = ri.rollout_id
		  join instances i on i.id = ri.instance_id
		  join product_versions v on v.id = ri.to_version_id
		  join products p on p.id = r.product_id
		 where r.kind = 'fix' and ri.state in ('failed', 'rolled_back')
		   and ri.finished_at > $1::timestamptz - interval '7 days'
		   and not exists (select 1 from fix_alerts a where a.item_id = ri.id
		        and (a.sent_at is not null or a.gave_up_at is not null or a.claimed_at > $1::timestamptz - $2::interval))
		 order by ri.finished_at, ri.id limit 20`, now, secs(fixAlertStale))
	if err != nil {
		return nil, fmt.Errorf("notify: fix failures due: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[FixFailure])
	if err != nil {
		return nil, fmt.Errorf("notify: fix failures scan: %w", err)
	}
	return out, nil
}

func (s FixAlertPG) Claim(ctx context.Context, item string, now time.Time) (bool, error) {
	var got bool
	err := s.Pool.QueryRow(ctx, `
		insert into fix_alerts (item_id, claimed_at) values ($1, $2::timestamptz)
		on conflict (item_id) do update set claimed_at = excluded.claimed_at
		  where fix_alerts.sent_at is null and fix_alerts.gave_up_at is null
		    and fix_alerts.claimed_at < $2 - $3::interval
		returning true`, item, now, secs(fixAlertStale)).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: fix alert claim: %w", err)
	}
	return got, nil
}

func (s FixAlertPG) Release(ctx context.Context, item string) error {
	_, err := s.Pool.Exec(ctx, `delete from fix_alerts where item_id = $1 and sent_at is null and gave_up_at is null`, item)
	return err
}

func (s FixAlertPG) Sent(ctx context.Context, item string, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `update fix_alerts set sent_at = $2 where item_id = $1`, item, now)
	return err
}

func (s FixAlertPG) GiveUp(ctx context.Context, item string, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `update fix_alerts set gave_up_at = $2, gave_up_why = 'telegram refused' where item_id = $1`, item, now)
	return err
}

// FixAlertSweeper tells the operators.
type FixAlertSweeper struct {
	st    FixAlertStore
	send  Sender
	chats []int64
	now   func() time.Time
	log   *slog.Logger
}

// NewFixAlertSweeper builds a sweeper; with no operator it does nothing.
func NewFixAlertSweeper(st FixAlertStore, send Sender, operators []string, now func() time.Time, log *slog.Logger) (*FixAlertSweeper, error) {
	if st == nil || send == nil || now == nil {
		return nil, errors.New("notify: a store, a sender and a clock are required")
	}
	if log == nil {
		log = slog.Default()
	}
	s := &FixAlertSweeper{st: st, send: send, now: now, log: log}
	for _, u := range operators {
		if chat, ok := chatID(u); ok {
			s.chats = append(s.chats, chat)
		}
	}
	return s, nil
}

// Sweep sends each due failure to every operator. It is done when one of them
// got it, given up when Telegram refuses them all, retried otherwise.
func (s *FixAlertSweeper) Sweep(ctx context.Context) (Result, error) {
	var res Result
	if len(s.chats) == 0 {
		return res, nil
	}
	now := s.now()
	due, err := s.st.Due(ctx, now)
	if err != nil {
		return res, err
	}
	for _, f := range due {
		won, err := s.st.Claim(ctx, f.Item, now)
		if err != nil {
			return res, err
		}
		if !won {
			res.Skipped++
			continue
		}
		if err := s.deliver(ctx, f, &res); err != nil {
			s.log.Error("fix alert not recorded", "item", f.Item, "err", err)
		}
	}
	return res, nil
}

func (s *FixAlertSweeper) deliver(ctx context.Context, f FixFailure, res *Result) error {
	delivered, transient := false, false
	for _, chat := range s.chats {
		err := s.send.Send(ctx, chat, composeFixAlert(f), nil)
		switch classify(err) {
		case outcomeOK:
			delivered = true
		case outcomePermanent:
		default:
			transient = true
		}
	}
	switch {
	case delivered:
		res.Sent++
		return s.st.Sent(ctx, f.Item, s.now())
	case transient:
		res.Retry++
		return s.st.Release(ctx, f.Item)
	}
	res.GaveUp++
	return s.st.GiveUp(ctx, f.Item, s.now())
}

func composeFixAlert(f FixFailure) *page.Page {
	return page.New(fa.DotStopped, lang.T("fix.title")).
		TextHTML(lang.T("fix.text", lang.V{"version": botkit.Esc(f.Version), "product": botkit.Esc(lang.ProductName("", f.Product)),
			"bot": botkit.Esc(f.Bot), "reason": botkit.Esc(f.Reason)})).
		Note(lang.T("fix.note"))
}
