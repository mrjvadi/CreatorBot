package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"
)

// Top-up notice kinds: the state the top-up was decided into, or a deposit
// below the requested amount (underpaid.go).
const (
	TopupApproved  = "approved"
	TopupRejected  = "rejected"
	TopupUnderpaid = "underpaid"
)

// TopupCandidate is a decided or underpaid top-up whose customer has not been
// told.
type TopupCandidate struct {
	ID          int64
	User        string // "user:<telegram id>"
	Kind        string
	AmountMinor int64
	Asset       string
	Note        string
	DecidedAt   time.Time
	// Tx and ReceivedMinor are the deposit of an underpaid notice.
	Tx            string
	ReceivedMinor int64
}

// TopupStore is the notice table plus the query for what is due.
type TopupStore interface {
	Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]TopupCandidate, error)
	Claim(ctx context.Context, c TopupCandidate, now time.Time, stale time.Duration) (bool, error)
	Release(ctx context.Context, c TopupCandidate) error
	Sent(ctx context.Context, c TopupCandidate, now time.Time) error
	GiveUp(ctx context.Context, c TopupCandidate, now time.Time, why string) error
}

// TopupPG is the Postgres TopupStore.
type TopupPG struct{ Pool *pgxpool.Pool }

var _ TopupStore = TopupPG{}

const topupDueSQL = `
select t.id, t.user_id, t.state::text, t.amount_minor, t.amount_asset, t.note, t.decided_at
  from topups t
 where t.state in ('approved', 'rejected')
   and t.decided_at is not null
   and t.decided_at > $1::timestamptz - $4::interval
   and not exists (
        select 1 from topup_notices n
         where n.topup_id = t.id and n.kind = t.state::text
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1::timestamptz - $3::interval))
 order by t.decided_at, t.id
 limit $2`

func secs(d time.Duration) string { return fmt.Sprintf("%d seconds", int(d.Seconds())) }

func (s TopupPG) Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]TopupCandidate, error) {
	rows, err := s.Pool.Query(ctx, topupDueSQL, now, limit, secs(stale), secs(window))
	if err != nil {
		return nil, fmt.Errorf("notify: topups due: %w", err)
	}
	defer rows.Close()
	var out []TopupCandidate
	for rows.Next() {
		var c TopupCandidate
		if err := rows.Scan(&c.ID, &c.User, &c.Kind, &c.AmountMinor, &c.Asset, &c.Note, &c.DecidedAt); err != nil {
			return nil, fmt.Errorf("notify: topups scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	short, err := s.underpaidDue(ctx, now, window, limit, stale)
	return append(out, short...), err
}

// Claim is true only for the caller whose insert created the row, or who took
// over a stale unfinished claim.
func (s TopupPG) Claim(ctx context.Context, c TopupCandidate, now time.Time, stale time.Duration) (bool, error) {
	if c.Kind == TopupUnderpaid {
		return s.claimUnderpaid(ctx, c, now, stale)
	}
	var got bool
	err := s.Pool.QueryRow(ctx, `
		insert into topup_notices (topup_id, kind, claimed_at) values ($1, $2, $3::timestamptz)
		on conflict (topup_id, kind) do update set claimed_at = excluded.claimed_at
		  where topup_notices.sent_at is null and topup_notices.gave_up_at is null
		    and topup_notices.claimed_at < $3 - $4::interval
		returning true`, c.ID, c.Kind, now, secs(stale)).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: topup claim: %w", err)
	}
	return got, nil
}

func (s TopupPG) Release(ctx context.Context, c TopupCandidate) error {
	if c.Kind == TopupUnderpaid {
		return s.releaseUnderpaid(ctx, c)
	}
	_, err := s.Pool.Exec(ctx, `delete from topup_notices
		 where topup_id = $1 and kind = $2 and sent_at is null and gave_up_at is null`, c.ID, c.Kind)
	return err
}

func (s TopupPG) Sent(ctx context.Context, c TopupCandidate, now time.Time) error {
	if c.Kind == TopupUnderpaid {
		return s.settleUnderpaid(ctx, c, &now, nil, "")
	}
	_, err := s.Pool.Exec(ctx, `update topup_notices set sent_at = $3 where topup_id = $1 and kind = $2`, c.ID, c.Kind, now)
	return err
}

func (s TopupPG) GiveUp(ctx context.Context, c TopupCandidate, now time.Time, why string) error {
	if c.Kind == TopupUnderpaid {
		return s.settleUnderpaid(ctx, c, nil, &now, why)
	}
	_, err := s.Pool.Exec(ctx, `update topup_notices set gave_up_at = $3, gave_up_why = $4 where topup_id = $1 and kind = $2`,
		c.ID, c.Kind, now, why)
	return err
}

// TopupConfig tunes a TopupSweeper.
type TopupConfig struct {
	// WalletBotUsername is walletbot's @name for the button; empty hides it.
	WalletBotUsername string
	// WalletBotName, when set, gives that username as it is now.
	WalletBotName func() string
	Batch         int           // notices per pass (default 200)
	Pace          time.Duration // pause between sends (default 50ms)
	Stale         time.Duration // age of an unfinished claim before takeover (default 15m)
	// Window is how far back a decision still counts as news (default 24h).
	Window time.Duration
}

// TopupSweeper tells customers their top-up was decided. It never reads or
// writes the top-up: the decision, and the credit behind it, are already made.
type TopupSweeper struct {
	st    TopupStore
	send  Sender
	cfg   TopupConfig
	now   func() time.Time
	log   *slog.Logger
	sleep func(context.Context, time.Duration)
}

// NewTopupSweeper builds a sweeper.
func NewTopupSweeper(st TopupStore, send Sender, now func() time.Time, cfg TopupConfig, log *slog.Logger) (*TopupSweeper, error) {
	if st == nil || send == nil || now == nil {
		return nil, errors.New("notify: a store, a sender and a clock are required")
	}
	if cfg.Batch <= 0 {
		cfg.Batch = 200
	}
	if cfg.Pace <= 0 {
		cfg.Pace = 50 * time.Millisecond
	}
	if cfg.Stale <= 0 {
		cfg.Stale = 15 * time.Minute
	}
	if cfg.Window <= 0 {
		cfg.Window = 24 * time.Hour
	}
	cfg.WalletBotUsername = strings.TrimPrefix(strings.TrimSpace(cfg.WalletBotUsername), "@")
	if log == nil {
		log = slog.Default()
	}
	return &TopupSweeper{st: st, send: send, cfg: cfg, now: now, log: log, sleep: sleepCtx}, nil
}

// Sweep runs one pass: claim, send, record. A transient failure deletes the
// claim (retried next pass); a permanent refusal keeps it marked given up.
func (s *TopupSweeper) Sweep(ctx context.Context) (Result, error) {
	var res Result
	now := s.now()
	due, err := s.st.Due(ctx, now, s.cfg.Window, s.cfg.Batch, s.cfg.Stale)
	if err != nil {
		return res, err
	}
	for i, c := range due {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		chat, ok := chatID(c.User)
		if !ok {
			res.Skipped++
			continue
		}
		won, err := s.st.Claim(ctx, c, now, s.cfg.Stale)
		if err != nil {
			return res, err
		}
		if !won {
			res.Skipped++
			continue
		}
		sc, kb := s.Compose(c)
		err = s.send.Send(ctx, chat, sc, kb)
		switch classify(err) {
		case outcomeOK:
			if e := s.st.Sent(ctx, c, s.now()); e != nil {
				s.log.Error("topup notice sent but not recorded", "topup", c.ID, "kind", c.Kind, "err", e)
			}
			res.Sent++
		case outcomePermanent:
			if e := s.st.GiveUp(ctx, c, s.now(), "telegram refused"); e != nil {
				s.log.Error("topup notice give-up not recorded", "topup", c.ID, "kind", c.Kind, "err", e)
			}
			s.log.Warn("topup notice not deliverable; not retrying", "topup", c.ID, "kind", c.Kind, "user", c.User, "err", err)
			res.GaveUp++
		default:
			if e := s.st.Release(ctx, c); e != nil {
				s.log.Error("topup notice claim not released", "topup", c.ID, "kind", c.Kind, "err", e)
			}
			s.log.Warn("topup notice failed; will retry at the next sweep", "topup", c.ID, "kind", c.Kind, "err", err)
			res.Retry++
		}
		if i < len(due)-1 {
			s.sleep(ctx, s.cfg.Pace)
		}
	}
	return res, nil
}

// Compose builds the message and its one button (guide §8): a title with a
// status icon, one line of news, the details.
func (s *TopupSweeper) Compose(c TopupCandidate) (*page.Page, *tg.InlineKeyboardMarkup) {
	link, text := "", lang.T("btn.open_wallet")
	if c.Kind == TopupRejected {
		link, text = "topup", lang.T("btn.topup")
	}
	return topupPage(c), linkButton(bottoken.Read(s.cfg.WalletBotName, s.cfg.WalletBotUsername), link, text)
}

func topupPage(c TopupCandidate) *page.Page {
	amount := page.Strong(lang.T("label.amount"), money(c.Asset, c.AmountMinor))
	switch c.Kind {
	case TopupUnderpaid:
		return underpaidPage(c)
	case TopupApproved:
		return page.New(fa.DotActive, lang.T("topup.done")).Text(lang.T("topup.done_text")).Card(amount)
	}
	rows := []page.Row{amount}
	if n := cutRunes(strings.TrimSpace(c.Note), 200); n != "" {
		rows = append(rows, page.KV(lang.T("label.reason"), n))
	}
	return page.New(fa.DotStopped, lang.T("topup.rejected")).Card(rows...).Note(lang.T("topup.rejected_note"))
}

// TopupToken picks the bot token top-up notices are sent with: walletbot's
// (TOPUP_NOTICE_BOT_TOKEN) when set, otherwise creatorbot's. fromCreator is
// true on the fallback, so the caller can log once that notices come from
// creatorbot.
func TopupToken(topup, creator string) (token string, fromCreator bool) {
	if topup = strings.TrimSpace(topup); topup != "" {
		return topup, false
	}
	return strings.TrimSpace(creator), true
}
