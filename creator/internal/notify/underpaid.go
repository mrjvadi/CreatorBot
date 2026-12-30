package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mrjvadi/creator/internal/lang"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// One notice per underpaid deposit (0033), while its request is still waiting:
// once it is decided, the notice of the decision says what happened.
const underpaidDueSQL = `
select t.id, t.user_id, t.amount_minor, t.amount_asset, d.created_at, d.tx_hash, d.amount_nano
  from ton_deposits d join topups t on t.id = d.topup_id
 where d.outcome = 'underpaid' and t.state = 'pending'
   and d.created_at > $1::timestamptz - $4::interval
   and not exists (
        select 1 from underpaid_notices n
         where n.tx_hash = d.tx_hash
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1::timestamptz - $3::interval))
 order by d.created_at, d.tx_hash
 limit $2`

func (s TopupPG) underpaidDue(ctx context.Context, now time.Time, window time.Duration, limit int, stale time.Duration) ([]TopupCandidate, error) {
	rows, err := s.Pool.Query(ctx, underpaidDueSQL, now, limit, secs(stale), secs(window))
	if err != nil {
		return nil, fmt.Errorf("notify: underpaid due: %w", err)
	}
	defer rows.Close()
	var out []TopupCandidate
	for rows.Next() {
		c := TopupCandidate{Kind: TopupUnderpaid}
		if err := rows.Scan(&c.ID, &c.User, &c.AmountMinor, &c.Asset, &c.DecidedAt, &c.Tx, &c.ReceivedMinor); err != nil {
			return nil, fmt.Errorf("notify: underpaid scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s TopupPG) claimUnderpaid(ctx context.Context, c TopupCandidate, now time.Time, stale time.Duration) (bool, error) {
	var got bool
	err := s.Pool.QueryRow(ctx, `
		insert into underpaid_notices (tx_hash, claimed_at) values ($1, $2::timestamptz)
		on conflict (tx_hash) do update set claimed_at = excluded.claimed_at
		  where underpaid_notices.sent_at is null and underpaid_notices.gave_up_at is null
		    and underpaid_notices.claimed_at < $2 - $3::interval
		returning true`, c.Tx, now, secs(stale)).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: underpaid claim: %w", err)
	}
	return got, nil
}

func (s TopupPG) releaseUnderpaid(ctx context.Context, c TopupCandidate) error {
	_, err := s.Pool.Exec(ctx, `delete from underpaid_notices
		 where tx_hash = $1 and sent_at is null and gave_up_at is null`, c.Tx)
	return err
}

func (s TopupPG) settleUnderpaid(ctx context.Context, c TopupCandidate, sent, gaveUp *time.Time, why string) error {
	_, err := s.Pool.Exec(ctx, `update underpaid_notices set sent_at = $2, gave_up_at = $3, gave_up_why = nullif($4, '')
		 where tx_hash = $1`, c.Tx, sent, gaveUp, why)
	return err
}

func underpaidPage(c TopupCandidate) *page.Page {
	return page.New("⚠️", lang.T("topup.underpaid")).
		Card(page.Strong(lang.T("label.received"), money(c.Asset, c.ReceivedMinor)),
			page.KV(lang.T("label.asked"), money(c.Asset, c.AmountMinor))).
		Warn(lang.T("topup.underpaid_warn")).
		Note(lang.T("topup.underpaid_note"))
}
