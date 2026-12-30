package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"
)

// "A new version is out" notices (UPGRADE-CHOICE.md §3). The platform never
// moves a bot to an ordinary release by itself, so the owner has to hear that
// one exists. Told once per (owner, version): the row in version_notices
// (migration 0018) is the claim, taken before the message is sent. Only
// non-security releases are announced this way: a security release is applied
// to every bot by the platform and its owners get the "security update" notice
// from the upgrade sweeper instead. Only owners whose running bot is OLDER
// than the release are told, and only while the release is recent (Window), so
// switching this on never replays history.

// VersionCandidate is an owner, a bot of theirs that runs an older release,
// and the release.
type VersionCandidate struct {
	User         string // "user:<telegram id>"
	VersionID    string
	Version      string
	Notes        string
	ProductTitle string
	Instance     string // one of their bots of that product, for the button
	ReleasedAt   time.Time

	// Withdrawn marks the "this release was withdrawn" notice; Reason is the
	// operator's words. Both are empty for a "new release" notice.
	Withdrawn bool
	Reason    string
}

// VersionStore is the notice table plus the query for what is due.
type VersionStore interface {
	Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]VersionCandidate, error)
	Claim(ctx context.Context, c VersionCandidate, now time.Time, stale time.Duration) (bool, error)
	Release(ctx context.Context, c VersionCandidate) error
	Sent(ctx context.Context, c VersionCandidate, now time.Time) error
	GiveUp(ctx context.Context, c VersionCandidate, now time.Time, why string) error
}

// VersionPG is the Postgres VersionStore.
type VersionPG struct{ Pool *pgxpool.Pool }

var _ VersionStore = VersionPG{}

const versionDueSQL = `
select distinct on (s.user_id, v.id)
       s.user_id, v.id, v.version, v.notes, pr.title, i.id, v.released_at
  from product_versions v
  join products pr on pr.id = v.product_id
  join instances i on i.product_id = v.product_id and i.desired = 'running'
  join subscriptions s on s.id = i.subscription_id
  join product_versions cur on cur.id = i.version_id
 -- a fix is installed by creator, never advertised as a new version
 where v.released and not v.security and not v.fix
   and v.released_at > $1::timestamptz - $4::interval
   and release_before(cur.id, v.id)
   and not exists (
        select 1 from version_notices n
         where n.user_id = s.user_id and n.version_id = v.id
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1::timestamptz - $3::interval))
 order by s.user_id, v.id, i.id
 limit $2`

func (s VersionPG) Due(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]VersionCandidate, error) {
	rows, err := s.Pool.Query(ctx, versionDueSQL, now, limit, secs(stale), secs(window))
	if err != nil {
		return nil, fmt.Errorf("notify: versions due: %w", err)
	}
	defer rows.Close()
	var out []VersionCandidate
	for rows.Next() {
		var c VersionCandidate
		if err := rows.Scan(&c.User, &c.VersionID, &c.Version, &c.Notes, &c.ProductTitle, &c.Instance, &c.ReleasedAt); err != nil {
			return nil, fmt.Errorf("notify: versions scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Claim is true only for the caller whose insert created the row, or who took
// over a stale unfinished claim.
func (s VersionPG) Claim(ctx context.Context, c VersionCandidate, now time.Time, stale time.Duration) (bool, error) {
	return claimNotice(ctx, s.Pool, "version_notices", c, now, stale)
}

func (s VersionPG) Release(ctx context.Context, c VersionCandidate) error {
	return releaseNotice(ctx, s.Pool, "version_notices", c)
}

func (s VersionPG) Sent(ctx context.Context, c VersionCandidate, now time.Time) error {
	return sentNotice(ctx, s.Pool, "version_notices", c, now)
}

func (s VersionPG) GiveUp(ctx context.Context, c VersionCandidate, now time.Time, why string) error {
	return giveUpNotice(ctx, s.Pool, "version_notices", c, now, why)
}

// The four notice operations are the same for every table of the claim-then-
// send pattern (version_notices, withdrawn_notices); table is always one of
// this package's own constants, never input.

func claimNotice(ctx context.Context, pool *pgxpool.Pool, table string, c VersionCandidate, now time.Time, stale time.Duration) (bool, error) {
	var got bool
	err := pool.QueryRow(ctx, `
		insert into `+table+` (user_id, version_id, claimed_at) values ($1, $2, $3::timestamptz)
		on conflict (user_id, version_id) do update set claimed_at = excluded.claimed_at
		  where `+table+`.sent_at is null and `+table+`.gave_up_at is null
		    and `+table+`.claimed_at < $3 - $4::interval
		returning true`, c.User, c.VersionID, now, secs(stale)).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: version claim: %w", err)
	}
	return got, nil
}

func releaseNotice(ctx context.Context, pool *pgxpool.Pool, table string, c VersionCandidate) error {
	_, err := pool.Exec(ctx, `delete from `+table+` where user_id = $1 and version_id = $2 and sent_at is null and gave_up_at is null`, c.User, c.VersionID)
	return err
}

func sentNotice(ctx context.Context, pool *pgxpool.Pool, table string, c VersionCandidate, now time.Time) error {
	_, err := pool.Exec(ctx, `update `+table+` set sent_at = $3 where user_id = $1 and version_id = $2`, c.User, c.VersionID, now)
	return err
}

func giveUpNotice(ctx context.Context, pool *pgxpool.Pool, table string, c VersionCandidate, now time.Time, why string) error {
	_, err := pool.Exec(ctx, `update `+table+` set gave_up_at = $3, gave_up_why = $4 where user_id = $1 and version_id = $2`, c.User, c.VersionID, now, why)
	return err
}

// VersionConfig tunes a VersionSweeper.
type VersionConfig struct {
	Batch  int           // notices per pass (default 200)
	Pace   time.Duration // pause between sends (default 50ms)
	Stale  time.Duration // age of an unfinished claim before takeover (default 15m)
	Window time.Duration // how long a release still counts as news (default 72h)

	// BotUsername is creatorbot's @name for the button; empty hides it.
	BotUsername string
	// BotName, when set, gives that username as it is now.
	BotName func() string
}

// maxNoteRunes keeps the message short; the full note is on the bot's page.
const maxNoteRunes = 300

// VersionSweeper tells owners a new release is out. It never reads or writes
// a bot or a release.
type VersionSweeper struct {
	st    VersionStore
	send  Sender
	cfg   VersionConfig
	now   func() time.Time
	log   *slog.Logger
	sleep func(context.Context, time.Duration)
}

// NewVersionSweeper builds a sweeper.
func NewVersionSweeper(st VersionStore, send Sender, now func() time.Time, cfg VersionConfig, log *slog.Logger) (*VersionSweeper, error) {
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
		cfg.Window = 72 * time.Hour
	}
	cfg.BotUsername = strings.TrimPrefix(strings.TrimSpace(cfg.BotUsername), "@")
	if log == nil {
		log = slog.Default()
	}
	return &VersionSweeper{st: st, send: send, cfg: cfg, now: now, log: log, sleep: sleepCtx}, nil
}

// Sweep runs one pass: claim, send, record. A transient failure deletes the
// claim (retried next pass); a permanent refusal keeps it marked given up.
func (s *VersionSweeper) Sweep(ctx context.Context) (Result, error) {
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
				s.log.Error("version notice sent but not recorded", "user", c.User, "version", c.VersionID, "err", e)
			}
			res.Sent++
		case outcomePermanent:
			if e := s.st.GiveUp(ctx, c, s.now(), "telegram refused"); e != nil {
				s.log.Error("version notice give-up not recorded", "user", c.User, "version", c.VersionID, "err", e)
			}
			s.log.Warn("version notice not deliverable; not retrying", "user", c.User, "err", err)
			res.GaveUp++
		default:
			if e := s.st.Release(ctx, c); e != nil {
				s.log.Error("version notice claim not released", "user", c.User, "version", c.VersionID, "err", e)
			}
			s.log.Warn("version notice failed; will retry at the next sweep", "user", c.User, "err", err)
			res.Retry++
		}
		if i < len(due)-1 {
			s.sleep(ctx, s.cfg.Pace)
		}
	}
	return res, nil
}

// Compose builds the message and its button. The release note is cut to a
// short length.
func (s *VersionSweeper) Compose(c VersionCandidate) (*page.Page, *tg.InlineKeyboardMarkup) {
	if c.Withdrawn {
		return s.composeWithdrawn(c)
	}
	sc := page.New("🆕", lang.T("version.new")).TextHTML(versionText(c, "version.text", "version.text_of"))
	if note := cutRunes(strings.TrimSpace(c.Notes), maxNoteRunes); note != "" {
		sc.Text(note)
	}
	return sc.Note(lang.T("version.stays")), s.button(c)
}

// versionText names the release, and its product when the notice knows it, as
// markup.
func versionText(c VersionCandidate, bare, named string) string {
	v := lang.V{"version": botkit.Esc(c.Version)}
	if c.ProductTitle == "" {
		return lang.T(bare, v)
	}
	v["product"] = botkit.Esc(lang.ProductName("", c.ProductTitle))
	return lang.T(named, v)
}

func (s *VersionSweeper) button(c VersionCandidate) *tg.InlineKeyboardMarkup {
	payload := ""
	if rest, ok := strings.CutPrefix(c.Instance, "inst:"); ok && botkit.ValidPayload("bot_"+rest) {
		payload = "bot_" + rest
	}
	return linkButton(bottoken.Read(s.cfg.BotName, s.cfg.BotUsername), payload, lang.T("btn.versions"))
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}
