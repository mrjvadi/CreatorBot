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

// Upgrade notices: once an instance has really been moved to another release,
// its owner is told, once. The same claim before send as the other notices
// (migrations 0017 and 0018, upgrade_notices). What the message says follows
// UPGRADE-CHOICE.md §3:
//
//   - customer: the owner's own change reached 'done' (up or down): "your bot
//     went to version X";
//   - not_applied: the owner's change was rolled back by the agent or failed:
//     "version X did not come up; the bot went back" / "could not be installed";
//   - security: a fleet rollout of a security release moved the bot;
//   - fix: an automatic rollout of a bug fix moved the bot;
//   - upgrade: an operator's upgrade of one bot (and the pre-0018 renewal
//     upgrades still running), told only when it went UP.
//
// An operator's rollback tells nobody, and neither does a skipped item.

// UpgradeCandidate is a finished upgrade whose customer has not been told.
type UpgradeCandidate struct {
	Item       string
	User       string // "user:<telegram id>"
	Title      string
	Username   string
	Version    string // the release it now runs (customer: the one asked for)
	FinishedAt time.Time

	// Kind is which words to use: upgrade, customer, security or
	// not_applied (see above). State is the item's final state, to tell a
	// change the agent rolled back from one that failed.
	Kind  string
	State string
}

// UpgradeStore is the notice table plus the query for what is due.
type UpgradeStore interface {
	Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]UpgradeCandidate, error)
	Claim(ctx context.Context, c UpgradeCandidate, now time.Time, stale time.Duration) (bool, error)
	Release(ctx context.Context, c UpgradeCandidate) error
	Sent(ctx context.Context, c UpgradeCandidate, now time.Time) error
	GiveUp(ctx context.Context, c UpgradeCandidate, now time.Time, why string) error
}

// UpgradePG is the Postgres UpgradeStore.
type UpgradePG struct{ Pool *pgxpool.Pool }

var _ UpgradeStore = UpgradePG{}

const upgradeDueSQL = `
select ri.id, s.user_id, i.title, i.username, vt.version, ri.finished_at,
       case when r.kind = 'customer' and ri.state = 'done' then 'customer'
            when r.kind = 'customer' then 'not_applied'
            when r.kind = 'fleet' and vt.security then 'security'
            when r.kind = 'fix' then 'fix'
            else 'upgrade' end,
       ri.state
  from rollout_items ri
  join rollouts r on r.id = ri.rollout_id
  join instances i on i.id = ri.instance_id
  join subscriptions s on s.id = i.subscription_id
  join product_versions vt on vt.id = ri.to_version_id
  join product_versions vf on vf.id = ri.from_version_id
 where ((r.kind = 'customer' and ri.state in ('done', 'rolled_back', 'failed'))
        or (ri.state = 'done' and r.kind in ('fleet', 'single', 'renewal', 'fix')
            and release_before(vf.id, vt.id)))
   and i.desired <> 'removed'
   and ri.finished_at > $1::timestamptz - $4::interval
   and not exists (
        select 1 from upgrade_notices n
         where n.item_id = ri.id
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1::timestamptz - $3::interval))
 order by ri.finished_at, ri.id
 limit $2`

func (s UpgradePG) Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]UpgradeCandidate, error) {
	rows, err := s.Pool.Query(ctx, upgradeDueSQL, now, limit, secs(stale), secs(window))
	if err != nil {
		return nil, fmt.Errorf("notify: upgrades due: %w", err)
	}
	defer rows.Close()
	var out []UpgradeCandidate
	for rows.Next() {
		var c UpgradeCandidate
		if err := rows.Scan(&c.Item, &c.User, &c.Title, &c.Username, &c.Version, &c.FinishedAt, &c.Kind, &c.State); err != nil {
			return nil, fmt.Errorf("notify: upgrades scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Claim is true only for the caller whose insert created the row, or who took
// over a stale unfinished claim.
func (s UpgradePG) Claim(ctx context.Context, c UpgradeCandidate, now time.Time, stale time.Duration) (bool, error) {
	var got bool
	err := s.Pool.QueryRow(ctx, `
		insert into upgrade_notices (item_id, claimed_at, kind) values ($1, $2::timestamptz, $4)
		on conflict (item_id) do update set claimed_at = excluded.claimed_at
		  where upgrade_notices.sent_at is null and upgrade_notices.gave_up_at is null
		    and upgrade_notices.claimed_at < $2 - $3::interval
		returning true`, c.Item, now, secs(stale), c.Kind).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: upgrade claim: %w", err)
	}
	return got, nil
}

func (s UpgradePG) Release(ctx context.Context, c UpgradeCandidate) error {
	_, err := s.Pool.Exec(ctx, `delete from upgrade_notices where item_id = $1 and sent_at is null and gave_up_at is null`, c.Item)
	return err
}

func (s UpgradePG) Sent(ctx context.Context, c UpgradeCandidate, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `update upgrade_notices set sent_at = $2 where item_id = $1`, c.Item, now)
	return err
}

func (s UpgradePG) GiveUp(ctx context.Context, c UpgradeCandidate, now time.Time, why string) error {
	_, err := s.Pool.Exec(ctx, `update upgrade_notices set gave_up_at = $2, gave_up_why = $3 where item_id = $1`, c.Item, now, why)
	return err
}

// UpgradeConfig tunes an UpgradeSweeper.
type UpgradeConfig struct {
	Batch  int           // notices per pass (default 200)
	Pace   time.Duration // pause between sends (default 50ms)
	Stale  time.Duration // age of an unfinished claim before takeover (default 15m)
	Window time.Duration // how far back a finished upgrade still counts as news (default 24h)
}

// UpgradeSweeper tells customers their bot was updated. It never reads or
// writes the upgrade: it is already done.
type UpgradeSweeper struct {
	st    UpgradeStore
	send  Sender
	cfg   UpgradeConfig
	now   func() time.Time
	log   *slog.Logger
	sleep func(context.Context, time.Duration)
}

// NewUpgradeSweeper builds a sweeper.
func NewUpgradeSweeper(st UpgradeStore, send Sender, now func() time.Time, cfg UpgradeConfig, log *slog.Logger) (*UpgradeSweeper, error) {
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
	if log == nil {
		log = slog.Default()
	}
	return &UpgradeSweeper{st: st, send: send, cfg: cfg, now: now, log: log, sleep: sleepCtx}, nil
}

// Sweep runs one pass: claim, send, record. A transient failure deletes the
// claim (retried next pass); a permanent refusal keeps it marked given up.
func (s *UpgradeSweeper) Sweep(ctx context.Context) (Result, error) {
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
		err = s.send.Send(ctx, chat, s.Compose(c), nil)
		switch classify(err) {
		case outcomeOK:
			if e := s.st.Sent(ctx, c, s.now()); e != nil {
				s.log.Error("upgrade notice sent but not recorded", "item", c.Item, "err", e)
			}
			res.Sent++
		case outcomePermanent:
			if e := s.st.GiveUp(ctx, c, s.now(), "telegram refused"); e != nil {
				s.log.Error("upgrade notice give-up not recorded", "item", c.Item, "err", e)
			}
			s.log.Warn("upgrade notice not deliverable; not retrying", "item", c.Item, "user", c.User, "err", err)
			res.GaveUp++
		default:
			if e := s.st.Release(ctx, c); e != nil {
				s.log.Error("upgrade notice claim not released", "item", c.Item, "err", e)
			}
			s.log.Warn("upgrade notice failed; will retry at the next sweep", "item", c.Item, "err", err)
			res.Retry++
		}
		if i < len(due)-1 {
			s.sleep(ctx, s.cfg.Pace)
		}
	}
	return res, nil
}

// Compose builds the message: a title, the news, one line of what to do if it
// was unexpected.
func (s *UpgradeSweeper) Compose(c UpgradeCandidate) *page.Page {
	// The words carry <code> around the version, so every value is escaped here.
	v := lang.V{"name": botkit.Esc(botName(c.Title, c.Username)), "version": botkit.Esc(c.Version)}
	news := func(dot, title, text, note string) *page.Page {
		sc := page.New(dot, lang.T(title)).TextHTML(lang.T(text, v))
		if note != "" {
			sc.Note(lang.T(note))
		}
		return sc
	}
	switch {
	case c.Kind == "customer":
		return news(fa.DotActive, "upgrade.changed", "upgrade.changed_text", "")
	case c.Kind == "fix":
		return news(fa.DotActive, "upgrade.fix", "upgrade.fix_text", "upgrade.nothing_to_do")
	case c.Kind == "security":
		return news(fa.DotActive, "upgrade.security", "upgrade.security_text", "upgrade.nothing_to_do")
	case c.Kind == "not_applied" && c.State == "failed":
		return news(fa.DotStopped, "upgrade.broken", "upgrade.broken_text", "upgrade.broken_note")
	case c.Kind == "not_applied":
		return news(fa.DotGrace, "upgrade.broken", "upgrade.back_text", "upgrade.data_safe")
	}
	return news(fa.DotActive, "upgrade.done", "upgrade.done_text", "upgrade.done_note")
}

// botName is how a message names the bot: its title, else its @username.
func botName(title, username string) string {
	switch {
	case title != "":
		return lang.T("upgrade.bot_named", lang.V{"title": title})
	case username != "":
		return lang.T("upgrade.bot_user", lang.V{"username": username})
	}
	return lang.T("notice.bot_yours")
}
