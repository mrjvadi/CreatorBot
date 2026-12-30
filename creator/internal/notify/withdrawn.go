package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// "This release was withdrawn" notices. The operator takes a broken release
// away from customers; bots already on it keep running, and their owners are
// told once, with the operator's reason, to move to another release. It is the
// version notice's claim-then-send path on its own table (withdrawn_notices,
// migration 0030) and the same sweeper; only the query and the words differ.

// WithdrawnPG is the Postgres VersionStore for withdrawn releases.
type WithdrawnPG struct{ Pool *pgxpool.Pool }

var _ VersionStore = WithdrawnPG{}

const withdrawnDueSQL = `
select distinct on (s.user_id, v.id)
       s.user_id, v.id, v.version, v.withdrawn_reason, pr.title, i.id, v.withdrawn_at
  from product_versions v
  join products pr on pr.id = v.product_id
  join instances i on i.version_id = v.id and i.desired = 'running'
  join subscriptions s on s.id = i.subscription_id
 where v.withdrawn_at is not null
   and not exists (
        select 1 from withdrawn_notices n
         where n.user_id = s.user_id and n.version_id = v.id
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1::timestamptz - $3::interval))
 order by s.user_id, v.id, i.id
 limit $2`

// Due lists owners whose running bot is on a withdrawn release and who have
// not been told. The window does not apply: a bot stays on a withdrawn
// release until its owner moves it.
func (s WithdrawnPG) Due(ctx context.Context, now time.Time, _ time.Duration, limit int, stale time.Duration) ([]VersionCandidate, error) {
	rows, err := s.Pool.Query(ctx, withdrawnDueSQL, now, limit, secs(stale))
	if err != nil {
		return nil, fmt.Errorf("notify: withdrawn due: %w", err)
	}
	defer rows.Close()
	var out []VersionCandidate
	for rows.Next() {
		c := VersionCandidate{Withdrawn: true}
		if err := rows.Scan(&c.User, &c.VersionID, &c.Version, &c.Reason, &c.ProductTitle, &c.Instance, &c.ReleasedAt); err != nil {
			return nil, fmt.Errorf("notify: withdrawn scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s WithdrawnPG) Claim(ctx context.Context, c VersionCandidate, now time.Time, stale time.Duration) (bool, error) {
	return claimNotice(ctx, s.Pool, "withdrawn_notices", c, now, stale)
}

func (s WithdrawnPG) Release(ctx context.Context, c VersionCandidate) error {
	return releaseNotice(ctx, s.Pool, "withdrawn_notices", c)
}

func (s WithdrawnPG) Sent(ctx context.Context, c VersionCandidate, now time.Time) error {
	return sentNotice(ctx, s.Pool, "withdrawn_notices", c, now)
}

func (s WithdrawnPG) GiveUp(ctx context.Context, c VersionCandidate, now time.Time, why string) error {
	return giveUpNotice(ctx, s.Pool, "withdrawn_notices", c, now, why)
}

func (s *VersionSweeper) composeWithdrawn(c VersionCandidate) (*page.Page, *tg.InlineKeyboardMarkup) {
	sc := page.New("⚠️", lang.T("version.withdrawn")).TextHTML(versionText(c, "version.withdrawn_text", "version.withdrawn_text_of"))
	if reason := cutRunes(strings.TrimSpace(c.Reason), maxNoteRunes); reason != "" {
		sc.Card(page.KV(lang.T("label.reason"), reason))
	}
	return sc.Note(lang.T("version.withdrawn_note")), s.button(c)
}
