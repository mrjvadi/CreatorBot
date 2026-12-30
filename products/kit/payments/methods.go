package payments

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Method is one way of paying of this bot.
type Method struct {
	ID       int64
	Kind     string
	Label    string
	Enabled  bool
	Position int
	Min, Max int64 // 0: no limit; in the minor unit of the order's currency
	Note     string
	// Values are the public fields; SecretSet names the secret fields that
	// hold a value. Secrets never leave the engine.
	Values             map[string]string
	SecretSet          []string
	PublicID           string
	MinAccountDays     int
	AutoApproveMinutes int
	Version            int64
	CreatedAt          time.Time
	// Problem is the gateway's refusal of the method's setup, "" for none.
	Problem string

	secret []byte
}

const methodCols = `id, kind, label, enabled, position, min_minor, max_minor, note, config, secret, public_id,
	min_account_days, auto_approve_minutes, version, created_at, problem`

func (e *Engine) scanMethod(r pgx.Row) (Method, error) {
	var m Method
	var cfg []byte
	err := r.Scan(&m.ID, &m.Kind, &m.Label, &m.Enabled, &m.Position, &m.Min, &m.Max, &m.Note, &cfg, &m.secret,
		&m.PublicID, &m.MinAccountDays, &m.AutoApproveMinutes, &m.Version, &m.CreatedAt, &m.Problem)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.Values = map[string]string{}
	if err := json.Unmarshal(cfg, &m.Values); err != nil {
		return m, err
	}
	m.SecretSet = []string{}
	if sec, err := e.open(m); err == nil {
		for k := range sec {
			m.SecretSet = append(m.SecretSet, k)
		}
		slices.Sort(m.SecretSet)
	}
	return m, nil
}

func (e *Engine) aad(kind string) string { return e.c.Instance + "|pay_methods|" + kind }

// open decrypts a method's secrets.
func (e *Engine) open(m Method) (map[string]string, error) {
	out := map[string]string{}
	if len(m.secret) == 0 {
		return out, nil
	}
	raw, err := e.c.Box.Open(m.secret, e.aad(m.Kind))
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal([]byte(raw), &out)
}

// Secret is one stored secret of a kind's method, "" when there is none: for a
// product that keeps a copy where an earlier version of it reads.
func (e *Engine) Secret(ctx context.Context, kind, field string) (string, error) {
	m, err := e.Method(ctx, kind)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sec, err := e.open(m)
	return sec[field], err
}

// config is the method's values with the secrets opened, for a driver.
func (e *Engine) config(m Method) (gateway.Config, error) {
	sec, err := e.open(m)
	if err != nil {
		return nil, err
	}
	out := gateway.Config{}
	for k, v := range m.Values {
		out[k] = v
	}
	for k, v := range sec {
		out[k] = v
	}
	return out, nil
}

// Methods lists this bot's methods in the order they are offered; never nil.
func (e *Engine) Methods(ctx context.Context) ([]Method, error) {
	rows, err := e.c.DB.Query(ctx, `select `+methodCols+` from pay_methods order by position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Method{}
	for rows.Next() {
		m, err := e.scanMethod(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (e *Engine) methodBy(ctx context.Context, q rowQuerier, where string, args ...any) (Method, error) {
	return e.scanMethod(q.QueryRow(ctx, `select `+methodCols+` from pay_methods where `+where, args...))
}

// Method is the method of a kind.
func (e *Engine) Method(ctx context.Context, kind string) (Method, error) {
	return e.methodBy(ctx, e.c.DB, `kind = $1`, kind)
}

// Order puts the methods in the order of kinds; a kind left out stays after.
func (e *Engine) Order(ctx context.Context, kinds []string) error {
	return e.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update pay_methods set position = position + $1`, len(kinds)+1); err != nil {
			return err
		}
		for i, k := range kinds {
			if _, err := tx.Exec(ctx, `update pay_methods set position = $2 where kind = $1`, k, i+1); err != nil {
				return err
			}
		}
		return nil
	})
}

func jsonOf(v map[string]string) []byte {
	b, _ := json.Marshal(v)
	return b
}
