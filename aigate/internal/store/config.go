package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

// Settings reads the operator's settings.
func (s *Store) Settings(ctx context.Context) (aiv1.Settings, error) {
	var (
		v     aiv1.Settings
		setAt time.Time
	)
	err := s.pool.QueryRow(ctx, `select enabled, markup_bp, rate_nusd_per_ton, rate_set_at, rate_ttl_s,
		day_ceiling_nusd, requests_per_minute from settings`).Scan(&v.Enabled, &v.MarkupBP, &v.RateNanoUSDPerTON,
		&setAt, &v.RateTTLSeconds, &v.PlatformDayCeilingNanoUSD, &v.RequestsPerMinute)
	v.RateSetUnix = setAt.Unix()
	return v, wrap("settings", err)
}

// SaveSettings replaces the settings. The rate's clock restarts when the rate
// changed or newRate is set.
func (s *Store) SaveSettings(ctx context.Context, v aiv1.Settings, newRate bool, actor string, now time.Time) error {
	return s.inTx(ctx, "save settings", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update settings set enabled=$1, markup_bp=$2,
			rate_set_at = case when $7::boolean or rate_nusd_per_ton <> $3 then $8::timestamptz else rate_set_at end,
			rate_nusd_per_ton=$3, rate_ttl_s=$4, day_ceiling_nusd=$5, requests_per_minute=$6`,
			v.Enabled, v.MarkupBP, v.RateNanoUSDPerTON, v.RateTTLSeconds,
			v.PlatformDayCeilingNanoUSD, v.RequestsPerMinute, newRate, now); err != nil {
			return err
		}
		return audit(ctx, tx, actor, "settings.save", "")
	})
}

const modelColumns = `alias, upstream, model, fallback_upstream, fallback_model, in_nusd_mtok,
	out_nusd_mtok, max_output, enabled`

func scanModel(row pgx.Row) (aiv1.Model, error) {
	var m aiv1.Model
	err := row.Scan(&m.Alias, &m.Upstream, &m.Model, &m.FallbackUpstream, &m.FallbackModel,
		&m.InputNanoUSDPerMTok, &m.OutputNanoUSDPerMTok, &m.MaxOutputTokens, &m.Enabled)
	return m, err
}

// Model reads one alias.
func (s *Store) Model(ctx context.Context, alias string) (aiv1.Model, error) {
	m, err := scanModel(s.pool.QueryRow(ctx, `select `+modelColumns+` from models where alias=$1`, alias))
	return m, wrap("model", err)
}

// Models lists every alias.
func (s *Store) Models(ctx context.Context) ([]aiv1.Model, error) {
	rows, err := s.pool.Query(ctx, `select `+modelColumns+` from models order by alias`)
	if err != nil {
		return nil, wrap("models", err)
	}
	defer rows.Close()
	out := []aiv1.Model{}
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, wrap("models", err)
		}
		out = append(out, m)
	}
	return out, wrap("models", rows.Err())
}

// SaveModel creates or replaces an alias.
func (s *Store) SaveModel(ctx context.Context, m aiv1.Model, actor string) error {
	return s.inTx(ctx, "save model", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into models (`+modelColumns+`) values ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			on conflict (alias) do update set upstream=$2, model=$3, fallback_upstream=$4, fallback_model=$5,
			in_nusd_mtok=$6, out_nusd_mtok=$7, max_output=$8, enabled=$9`,
			m.Alias, m.Upstream, m.Model, m.FallbackUpstream, m.FallbackModel,
			m.InputNanoUSDPerMTok, m.OutputNanoUSDPerMTok, m.MaxOutputTokens, m.Enabled)
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor, "model.save", m.Alias)
	})
}

// Instance is the owner's switch for one bot.
type Instance struct {
	KeyHash    []byte
	Enabled    bool
	DailyLimit int64
}

// Instance reads a switch.
func (s *Store) Instance(ctx context.Context, id string) (Instance, error) {
	var i Instance
	err := s.pool.QueryRow(ctx, `select key_hash, enabled, daily_limit from instances where instance=$1`, id).
		Scan(&i.KeyHash, &i.Enabled, &i.DailyLimit)
	return i, wrap("instance", err)
}

// SetInstance writes a switch. A nil key hash keeps the stored one.
func (s *Store) SetInstance(ctx context.Context, id string, v Instance, actor string) error {
	return s.inTx(ctx, "set instance", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into instances (instance, key_hash, enabled, daily_limit)
			values ($1, coalesce($2::bytea, ''::bytea), $3, $4)
			on conflict (instance) do update set key_hash = coalesce($2::bytea, instances.key_hash),
			enabled=$3, daily_limit=$4, updated_at=now()`, id, v.KeyHash, v.Enabled, v.DailyLimit)
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor, "instance.set", id)
	})
}

func audit(ctx context.Context, tx pgx.Tx, actor, action, target string) error {
	_, err := tx.Exec(ctx, `insert into audit (actor, action, target) values ($1,$2,$3)`, actor, action, target)
	return err
}
