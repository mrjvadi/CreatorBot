// Package tonrate is this platform's consumer of the shared baseprog
// rate: baseprog serves all of the owner's projects, and its generic
// currency contract (svc.v1.currency.symbol, symbol "gram" — TON's
// listing name there) is what any of his projects calls directly.
// Only this platform's own Toman prices and nanoTON conversion live
// here; the rate itself is never fetched per bot, per project, from a
// hard-coded number or from an operator env var.
//
// Fail closed: no answer, a wrong symbol or currency, a non-positive
// price, or a quote older than MaxAge (or stamped in the future beyond a
// small skew) means no quote at all. A sale at a guessed or stale rate is
// worse than no sale.
package tonrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"
)

// Subject is baseprog's consumer currency endpoint (request-reply).
const Subject = "svc.v1.currency.symbol"

// Symbol is TON's canonical symbol in baseprog's catalog.
const Symbol = "gram"

// MaxAge bounds how old baseprog's quote may be and still price a sale.
const MaxAge = 5 * time.Minute

// futureSkew tolerates small clock differences between baseprog and us.
const futureSkew = time.Minute

// Owner prices, monthly, in Toman (owner decision 2026-12-31). These are
// the catalog numbers; the TON equivalent is always derived from the live
// baseprog rate at quote time, never stored.
const (
	BotMonthlyToman    int64 = 50000
	Package10Toman     int64 = 300000
	RAMPerGBMonthToman int64 = 100000
)

// ErrNoRate means no fresh rate: the caller must refuse the quote.
var ErrNoRate = errors.New("tonrate: no fresh TON rate from baseprog")

// Requester is the NATS request-reply seam (natsx.Conn.Raw satisfies it
// through an adapter in walletd; tests use a fake).
type Requester interface {
	Request(ctx context.Context, subject string, data []byte) ([]byte, error)
}

// Rate is one fresh baseprog quote: Toman per 1 TON.
type Rate struct {
	TomanPerTON int64
	UpdatedAt   time.Time
	Symbol      string
}

// Client reads the rate from baseprog.
type Client struct {
	Req Requester
	Now func() time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

type symbolReply struct {
	Symbol    string      `json:"symbol"`
	Price     json.Number `json:"price"`
	Currency  string      `json:"currency"`
	UpdatedAt string      `json:"updated_at"`
}

// tehran parses baseprog's naive "2006-01-02 15:04:05" stamp, which is a
// Tehran wall clock (see baseprog currency quality.go). RFC3339 stamps are
// accepted too.
var tehran = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		return time.FixedZone("+0330", 3*60*60+30*60)
	}
	return loc
}()

func parseStamp(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, tehran)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// Rate fetches and validates the current quote. Any doubt is ErrNoRate.
func (c *Client) Rate(ctx context.Context) (Rate, error) {
	if c == nil || c.Req == nil {
		return Rate{}, ErrNoRate
	}
	body, _ := json.Marshal(map[string]string{"symbol": Symbol, "currency": "IRT"})
	raw, err := c.Req.Request(ctx, Subject, body)
	if err != nil {
		return Rate{}, fmt.Errorf("%w: %v", ErrNoRate, err)
	}
	var rep symbolReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&rep); err != nil {
		return Rate{}, fmt.Errorf("%w: bad reply", ErrNoRate)
	}
	if rep.Symbol != Symbol || rep.Currency != "IRT" {
		return Rate{}, fmt.Errorf("%w: reply is %q in %q", ErrNoRate, rep.Symbol, rep.Currency)
	}
	price, err := rep.Price.Int64()
	if err != nil || price <= 0 {
		return Rate{}, fmt.Errorf("%w: price %q", ErrNoRate, rep.Price.String())
	}
	at, err := parseStamp(rep.UpdatedAt)
	if err != nil {
		return Rate{}, fmt.Errorf("%w: updated_at %q", ErrNoRate, rep.UpdatedAt)
	}
	now := c.now()
	if at.After(now.Add(futureSkew)) || now.Sub(at) > MaxAge {
		return Rate{}, fmt.Errorf("%w: quote from %s is not fresh", ErrNoRate, at.Format(time.RFC3339))
	}
	return Rate{TomanPerTON: price, UpdatedAt: at, Symbol: rep.Symbol}, nil
}

// NanoTON converts a Toman amount at this rate to integer nanoTON, rounded
// up, never float. Non-positive input is refused.
func (r Rate) NanoTON(toman int64) (int64, error) {
	if toman <= 0 || r.TomanPerTON <= 0 {
		return 0, ErrNoRate
	}
	// ceil(toman * 1e9 / rate), exact with big integers.
	num := new(big.Int).Mul(big.NewInt(toman), big.NewInt(1_000_000_000))
	den := big.NewInt(r.TomanPerTON)
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrNoRate
	}
	return q.Int64(), nil
}

// Quote is Rate + conversion in one step: the shared entry point.
func (c *Client) Quote(ctx context.Context, toman int64) (Rate, int64, error) {
	r, err := c.Rate(ctx)
	if err != nil {
		return Rate{}, 0, err
	}
	nano, err := r.NanoTON(toman)
	return r, nano, err
}
