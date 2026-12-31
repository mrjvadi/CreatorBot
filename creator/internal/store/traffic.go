package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Account traffic (LAW-TRAFFIC-01): one balance per customer account.
// Plan grants, purchases and admin edits raise granted_bytes; measured
// usage from every bot (and baseprog download/upload reports) raises
// used_bytes. Every change is one append-only traffic_ledger row whose id
// is the idempotency key, so a retry never grants or deducts twice.

// MaxTrafficReportBytes caps one measured delta. A report is a periodic
// delta, never a lifetime total; anything larger is a broken meter, and
// refusing it keeps one bad report from overflowing the account counters
// and wedging every later report behind it.
const MaxTrafficReportBytes = 1 << 40

// GlobalTrafficPrice is the one fixed traffic price for the whole platform.
// The owner has not set it yet: PriceSet stays false and traffic sale is
// closed until he sets the fixed nanoTON price and the unit it buys. No
// per-project price exists and no number is invented here.
var GlobalTrafficPrice = struct {
	PriceSet  bool
	NanoTON   int64
	UnitBytes int64
}{PriceSet: false}

func trafficStatus(user string, granted, used int64, bots []creatorv1.TrafficBotUsage) creatorv1.TrafficStatus {
	st := creatorv1.TrafficStatus{User: user, GrantedBytes: granted, UsedBytes: used,
		PriceSet: GlobalTrafficPrice.PriceSet, Bots: bots}
	if st.Bots == nil {
		st.Bots = []creatorv1.TrafficBotUsage{}
	}
	if used > granted {
		st.OverBytes = used - granted
		st.Open = true
	} else {
		st.RemainingBytes = granted - used
	}
	if GlobalTrafficPrice.PriceSet {
		st.PriceNanoTON = GlobalTrafficPrice.NanoTON
		st.PriceUnitBytes = GlobalTrafficPrice.UnitBytes
	}
	return st
}

func (s *Store) trafficBots(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, user string) ([]creatorv1.TrafficBotUsage, error) {
	rows, err := q.Query(ctx, `
		select u.instance_id, coalesce(p.slug,''), coalesce(p.title,''),
		       u.used_bytes, u.download_bytes, u.upload_bytes
		from traffic_usage u
		left join instances i on i.id = u.instance_id
		left join products p on p.id = i.product_id
		where u.user_id = $1 order by u.used_bytes desc, u.instance_id`, user)
	if err != nil {
		return nil, wrap("list traffic usage", err)
	}
	defer rows.Close()
	out := []creatorv1.TrafficBotUsage{}
	for rows.Next() {
		var b creatorv1.TrafficBotUsage
		if err := rows.Scan(&b.Instance, &b.Product, &b.Title, &b.UsedBytes, &b.DownloadBytes, &b.UploadBytes); err != nil {
			return nil, wrap("scan traffic usage", err)
		}
		out = append(out, b)
	}
	return out, wrap("list traffic usage", rows.Err())
}

// TrafficStatus reads one account's balance and per-bot usage.
func (s *Store) TrafficStatus(ctx context.Context, user string) (creatorv1.TrafficStatus, error) {
	var granted, used int64
	err := s.pool.QueryRow(ctx, `select granted_bytes, used_bytes from traffic_accounts where user_id = $1`, user).Scan(&granted, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		granted, used = 0, 0
	} else if err != nil {
		return creatorv1.TrafficStatus{}, wrap("read traffic account", err)
	}
	bots, err := s.trafficBots(ctx, s.pool, user)
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	return trafficStatus(user, granted, used, bots), nil
}

// grantTrafficTx adds granted bytes once, keyed by the ledger id.
func grantTrafficTx(ctx context.Context, tx pgx.Tx, id, user, kind string, bytes int64, reason string) error {
	if bytes <= 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		insert into traffic_ledger (id, user_id, kind, granted_delta, reason)
		values ($1,$2,$3,$4,$5) on conflict (id) do nothing`, id, user, kind, bytes, reason)
	if err != nil {
		return wrap("write traffic ledger", err)
	}
	if tag.RowsAffected() == 0 {
		return nil // already granted: a retry grants nothing twice
	}
	_, err = tx.Exec(ctx, `
		insert into traffic_accounts (user_id, granted_bytes) values ($1,$2)
		on conflict (user_id) do update
		set granted_bytes = traffic_accounts.granted_bytes + excluded.granted_bytes,
		    alert_open = traffic_accounts.used_bytes > traffic_accounts.granted_bytes + excluded.granted_bytes,
		    updated_at = now()`, user, bytes)
	return wrap("grant traffic", err)
}

// GrantPlanTraffic adds a bought/renewed plan's traffic to the account.
// Called inside the purchase transaction; key is the purchase/order id.
func grantPlanTrafficTx(ctx context.Context, tx pgx.Tx, key, user, planID string) error {
	var bytes int64
	if err := tx.QueryRow(ctx, `select traffic_bytes from plans where id = $1`, planID).Scan(&bytes); err != nil {
		return wrap("read plan traffic", err)
	}
	return grantTrafficTx(ctx, tx, "traffic:plan:"+key, user, "plan", bytes, planID)
}

func grantPackageTrafficTx(ctx context.Context, tx pgx.Tx, key, user, planID string) error {
	var bytes int64
	if err := tx.QueryRow(ctx, `select traffic_bytes from package_plans where id = $1`, planID).Scan(&bytes); err != nil {
		return wrap("read package traffic", err)
	}
	return grantTrafficTx(ctx, tx, "traffic:package:"+key, user, "package", bytes, planID)
}

// RecordTrafficUsage deducts one measured report from the account balance.
// The account is derived from the instance; a report naming another
// customer is impossible because the report carries no customer at all.
// Returns the account status and whether this report crossed the limit.
func (s *Store) RecordTrafficUsage(ctx context.Context, r creatorv1.TrafficReport) (creatorv1.TrafficStatus, bool, error) {
	if r.ReportID == "" || len(r.ReportID) > 200 || r.Instance == "" ||
		(r.Source != "bot" && r.Source != "baseprog") ||
		(r.Source == "baseprog" && r.Service == "") ||
		r.DownloadBytes < 0 || r.UploadBytes < 0 ||
		r.DownloadBytes > MaxTrafficReportBytes-r.UploadBytes ||
		r.DownloadBytes+r.UploadBytes == 0 {
		return creatorv1.TrafficStatus{}, false, fmt.Errorf("invalid traffic report")
	}
	total := r.DownloadBytes + r.UploadBytes
	var user string
	crossed := false
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			select s.user_id from instances i
			join subscriptions s on s.id = i.subscription_id
			where i.id = $1`, r.Instance).Scan(&user); err != nil {
			return wrap("find traffic instance owner", err)
		}
		tag, err := tx.Exec(ctx, `
			insert into traffic_reports (report_id, instance_id, user_id, source, service,
			                             download_bytes, upload_bytes, occurred_at)
			values ($1,$2,$3,$4,$5,$6,$7,$8)
			on conflict (instance_id, source, service, report_id) do nothing`,
			r.ReportID, r.Instance, user, r.Source, r.Service, r.DownloadBytes, r.UploadBytes, r.OccurredAt)
		if err != nil {
			return wrap("write traffic report", err)
		}
		if tag.RowsAffected() == 0 {
			// Redelivery: deducted once, never twice. The same report id
			// arriving with different bytes is not a redelivery, it is a
			// broken or forged meter, and it must not pass silently.
			var down, up int64
			if err := tx.QueryRow(ctx, `
				select download_bytes, upload_bytes from traffic_reports
				where instance_id = $1 and source = $2 and service = $3 and report_id = $4`,
				r.Instance, r.Source, r.Service, r.ReportID).Scan(&down, &up); err != nil {
				return wrap("read delivered traffic report", err)
			}
			if down != r.DownloadBytes || up != r.UploadBytes {
				return fmt.Errorf("traffic report %q redelivered with different bytes", r.ReportID)
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `
			insert into traffic_ledger (id, user_id, kind, instance_id, used_delta, reason)
			values ($1,$2,'usage',$3,$4,$5)`,
			fmt.Sprintf("traffic:usage:%q:%q:%q:%q", r.Instance, r.Source, r.Service, r.ReportID), user, r.Instance, total, r.Source+":"+r.Service); err != nil {
			return wrap("write traffic usage ledger", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into traffic_usage (instance_id, user_id, used_bytes, download_bytes, upload_bytes)
			values ($1,$2,$3,$4,$5)
			on conflict (instance_id, user_id) do update
			set used_bytes = traffic_usage.used_bytes + excluded.used_bytes,
			    download_bytes = traffic_usage.download_bytes + excluded.download_bytes,
			    upload_bytes = traffic_usage.upload_bytes + excluded.upload_bytes,
			    updated_at = now()`, r.Instance, user, total, r.DownloadBytes, r.UploadBytes); err != nil {
			return wrap("record bot traffic usage", err)
		}
		var wasOpen bool
		if err := tx.QueryRow(ctx, `
			insert into traffic_accounts (user_id, used_bytes, alert_open)
			values ($1,$2::bigint,$2::bigint > 0)
			on conflict (user_id) do update
			set used_bytes = traffic_accounts.used_bytes + excluded.used_bytes,
			    alert_open = traffic_accounts.used_bytes + excluded.used_bytes > traffic_accounts.granted_bytes,
			    updated_at = now()
			returning alert_open`, user, total).Scan(&wasOpen); err != nil {
			return wrap("deduct account traffic", err)
		}
		// Crossed means: open now, and the account was not already over
		// before this report (used-before <= granted).
		var granted, used int64
		if err := tx.QueryRow(ctx, `select granted_bytes, used_bytes from traffic_accounts where user_id = $1`, user).Scan(&granted, &used); err != nil {
			return wrap("read traffic account", err)
		}
		crossed = wasOpen && used-total <= granted
		return nil
	})
	if err != nil {
		return creatorv1.TrafficStatus{}, false, err
	}
	st, err := s.TrafficStatus(ctx, user)
	return st, crossed, err
}

// EditTraffic sets one account's total granted traffic (management edit),
// audited in the ledger under the caller's idempotency key.
func (s *Store) EditTraffic(ctx context.Context, req creatorv1.AdminTrafficEdit) (creatorv1.TrafficStatus, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into traffic_accounts (user_id) values ($1) on conflict do nothing`, req.User); err != nil {
			return wrap("open traffic account", err)
		}
		var granted int64
		if err := tx.QueryRow(ctx, `select granted_bytes from traffic_accounts where user_id = $1 for update`, req.User).Scan(&granted); err != nil {
			return wrap("lock traffic account", err)
		}
		tag, err := tx.Exec(ctx, `
			insert into traffic_ledger (id, user_id, kind, granted_delta, reason)
			values ($1,$2,'admin_edit',$3,$4) on conflict (id) do nothing`,
			"traffic:edit:"+req.Key, req.User, req.GrantedBytes-granted, req.Actor+": "+req.Reason)
		if err != nil {
			return wrap("write traffic edit ledger", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `
			update traffic_accounts set granted_bytes = $2,
			    alert_open = used_bytes > $2, updated_at = now()
			where user_id = $1`, req.User, req.GrantedBytes)
		return wrap("edit traffic account", err)
	})
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	return s.TrafficStatus(ctx, req.User)
}

// CreditTrafficPurchase adds bought traffic once, keyed by purchase key.
// The wallet debit happens in the API layer before this is called.
func (s *Store) CreditTrafficPurchase(ctx context.Context, key, user string, bytes int64) (creatorv1.TrafficStatus, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		return grantTrafficTx(ctx, tx, "traffic:purchase:"+key, user, "purchase", bytes, "traffic purchase")
	})
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	return s.TrafficStatus(ctx, user)
}

// AdminTraffic lists every account with usage, for the management report.
func (s *Store) AdminTraffic(ctx context.Context) (creatorv1.AdminTrafficReport, error) {
	rows, err := s.pool.Query(ctx, `select user_id, granted_bytes, used_bytes from traffic_accounts order by used_bytes desc, user_id`)
	if err != nil {
		return creatorv1.AdminTrafficReport{}, wrap("list traffic accounts", err)
	}
	defer rows.Close()
	out := creatorv1.AdminTrafficReport{Accounts: []creatorv1.TrafficStatus{}, PriceSet: GlobalTrafficPrice.PriceSet}
	type acc struct {
		user          string
		granted, used int64
	}
	var accs []acc
	for rows.Next() {
		var a acc
		if err := rows.Scan(&a.user, &a.granted, &a.used); err != nil {
			return out, wrap("scan traffic account", err)
		}
		accs = append(accs, a)
	}
	if err := rows.Err(); err != nil {
		return out, wrap("list traffic accounts", err)
	}
	for _, a := range accs {
		bots, err := s.trafficBots(ctx, s.pool, a.user)
		if err != nil {
			return out, err
		}
		out.Accounts = append(out.Accounts, trafficStatus(a.user, a.granted, a.used, bots))
	}
	return out, nil
}
