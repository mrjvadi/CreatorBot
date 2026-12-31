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

// Owner catalog prices are fixed in TON (owner correction 2026-12-31):
// the system runs on TON, so the sale amount is a fixed nanoTON number
// in source and never moves with the rate. The owner stated the prices
// in Toman (one bot 50000/month; every 10 bots in a package 300000;
// RAM and CPU together 100000 — the CPU quantity of that item is not
// specified in code or law yet, only its 1 GB RAM side was recorded);
// they were converted once, at the rate recorded below, and that
// conversion is history, not a live formula. Toman or the user's own
// currency is display only: at display time the fixed nanoTON price is
// converted with the day's baseprog rate, so if TON rises the Toman
// display rises (50000 -> 52000) while the charged TON stays fixed.
// Keeping a fixed Toman price and converting it to TON at sale time is
// forbidden.
//
// Conversion record: 1 TON = 211793 Toman, recorded 2026-12-31 12:25
// Asia/Tehran, the moment the owner stated the prices. Live baseprog
// was not reachable from the converting machine, so the rate was taken
// from a public market source for that moment (arznab.com TON/IRT,
// cross-checked against alanchand.com, one of baseprog's own currency
// providers, at 211846). Integer nanoTON, rounded up, never float.
const (
	ConversionTomanPerTON int64 = 211793

	BotMonthlyNanoTON  int64 = 236079569  // 50000 Toman at conversion
	Package10NanoTON   int64 = 1416477410 // 300000 Toman at conversion
	RAMCPUMonthNanoTON int64 = 472159137  // 100000 Toman at conversion, RAM and CPU together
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

// DisplayAmount converts a fixed nanoTON catalog price into whole units
// of a display currency at unitsPerTON (the day's baseprog rate for that
// currency, e.g. Toman per TON from Rate). Display only: the result is
// shown to the user and never charged. Rounded to nearest, never float;
// non-positive input is refused.
func DisplayAmount(nanoTON, unitsPerTON int64) (int64, error) {
	if nanoTON <= 0 || unitsPerTON <= 0 {
		return 0, ErrNoRate
	}
	num := new(big.Int).Mul(big.NewInt(nanoTON), big.NewInt(unitsPerTON))
	den := big.NewInt(1_000_000_000)
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrNoRate
	}
	return q.Int64(), nil
}

// Quote is Rate + conversion in one step. It converts an arbitrary
// Toman amount (e.g. a card-to-card top-up) at the live rate; catalog
// prices must NOT go through it — they are the fixed nanoTON constants
// above, and only their display conversion uses the live rate.
func (c *Client) Quote(ctx context.Context, toman int64) (Rate, int64, error) {
	r, err := c.Rate(ctx)
	if err != nil {
		return Rate{}, 0, err
	}
	nano, err := r.NanoTON(toman)
	return r, nano, err
}
