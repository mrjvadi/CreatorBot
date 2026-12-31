package payments

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/outgoing"
	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/secretbox"
	"github.com/mrjvadi/products/kit/trackcode"
)

// Switches of the capabilities (kit/features keys, all off by default).
const (
	FeatureOnline = "pay_online"
	FeatureSMS    = "pay_sms"
	FeatureAuto   = "pay_auto_approve"
)

// Config is what a product provides.
type Config struct {
	DB       *pgxpool.Pool // opened as the instance (kit/pgstore)
	Instance string
	Orders   Orders
	Events   Events // nil: nobody is told
	Box      *secretbox.Box
	Drivers  []gateway.Driver
	// Switch reads a feature switch; nil keeps every new capability off.
	Switch func(ctx context.Context, key string) bool
	// HTTP reaches the gateways; nil is the platform's outgoing exit.
	HTTP *http.Client
	// PublicURL is the bot's public https address, "" when it has none.
	PublicURL string
	BotUser   string // @username without the @, for the way back to the bot
	// USDRate is the platform's price of one dollar in toman, when fresh.
	USDRate func(ctx context.Context) (toman int64, ok bool)
	// TONRate is the platform's price of one TON in toman, when fresh. It
	// is the one shared path (wallet's svc.v1.wallet.ton.quote, backed by
	// baseprog's currency service); a bot never keeps its own rate. Nil or
	// not-ok means a Toman due is not offered in TON at all.
	TONRate func(ctx context.Context) (tomanPerTON int64, ok bool)
	Codes   trackcode.Space
	Now     func() time.Time
	Log     *slog.Logger
}

// Engine is safe for concurrent use and keeps no state of its own.
type Engine struct {
	c       Config
	drivers map[string]gateway.Driver
}

// New builds the engine.
func New(c Config) (*Engine, error) {
	if c.DB == nil || c.Orders == nil || c.Instance == "" {
		return nil, errors.New("payments: a database, an instance and the orders are required")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Transport: outgoing.Transport(), Timeout: 20 * time.Second}
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	e := &Engine{c: c, drivers: map[string]gateway.Driver{}}
	for _, d := range c.Drivers {
		k := d.Info().Kind
		if _, ok := e.drivers[k]; ok || isBuiltin(k) || k == "" {
			return nil, errors.New("payments: a driver kind is empty or taken: " + k)
		}
		e.drivers[k] = d
	}
	return e, nil
}

func isBuiltin(kind string) bool {
	switch kind {
	case KindWallet, KindCard, KindStars, KindTON, KindTRON:
		return true
	}
	return false
}

func (e *Engine) on(ctx context.Context, key string) bool {
	return e.c.Switch != nil && e.c.Switch(ctx, key)
}

// now is the engine's clock, cut to what the database keeps.
func (e *Engine) now() time.Time { return e.c.Now().UTC().Truncate(time.Microsecond) }

// inTx runs f in one transaction, again if the database broke a deadlock or a
// serialisation on it.
func (e *Engine) inTx(ctx context.Context, f func(pgx.Tx) error) error {
	var err error
	for range 3 {
		if err = e.tx(ctx, f); !retryable(err) {
			return err
		}
	}
	return err
}

func (e *Engine) tx(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := e.c.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func retryable(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "40P01" || pg.Code == "40001")
}

func unique(err error) bool { return pgCode(err, "23505") }

func pgCode(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

// Now is the engine's clock.
func (e *Engine) Now() time.Time { return e.now() }
