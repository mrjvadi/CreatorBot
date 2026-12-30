// Package discount is the discount codes of a shop: what a code takes off,
// the codes table, the reservation of a use inside the order's own
// transaction, the limit on guessing and the panel routes. A product keeps the
// tables (see Schema) and says what is being bought.
//
// A product adopts it in a few lines:
//
//	codes := discount.New(discount.Config{DB: pool, Instance: "shop_current_instance()"})
//	// bot: check what a customer typed, guesses counted
//	err := codes.Try(ctx, user, time.Now(), func() error { _, err := codes.Quote(ctx, text, order, time.Now()); return err })
//	// store: inside the transaction that makes the order
//	q, err := codes.Lock(ctx, tx, discount.Ref{Code: text}, discount.Order{User: user, Base: price, Currency: "IRT"}, now)
//	// charge q.Pay, then
//	err = codes.Use(ctx, tx, orderID, q.ID, user)
//	// when the order is cancelled, rejected, refunded or expires
//	err = codes.Release(ctx, tx, orderID)
//	// panel
//	discount.HTTP{Codes: codes, ...}.Register(mux)
package discount

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/pgstore"
)

// Schema is the shape a product's migration gives its tables: instance_id
// defaults to the product's identity function, RLS is forced, and order_id is
// whatever identifies the product's order (bigint or text).
//
//	discount_codes (instance_id, id int identity, code text unique per instance, percent int null,
//	                amount_minor bigint null, currency text, max_uses int, per_user int, min_order_minor bigint,
//	                expires_at timestamptz null, enabled bool, created_at timestamptz)
//	discount_uses  (instance_id, order_id, code_id, user_id bigint, created_at, released_at null,
//	                primary key (instance_id, order_id))   -- no delete: a use is released
//	code_tries     (instance_id, id bigint identity, user_id bigint, at timestamptz)
//
// A product that quotes before an order exists (see Select) also needs
//
//	discount_selections (instance_id, user_id bigint, target text, code_id int,
//	                     created_at, primary key (instance_id, user_id, target))
const Schema = "discount_codes, discount_uses, code_tries"

// Why a code was refused.
var (
	// ErrUnknown covers a code that does not exist, is off or has expired: a
	// customer is not told which.
	ErrUnknown  = errors.New("discount: the code is not valid")
	ErrUsedUp   = errors.New("discount: the code has no uses left")
	ErrPerUser  = errors.New("discount: the customer already used this code")
	ErrMinOrder = errors.New("discount: the order is too small for this code")
	ErrNotHere  = errors.New("discount: the code cannot be used on this order")
	// ErrTooMany means the customer has guessed too often lately.
	ErrTooMany = errors.New("discount: too many wrong codes")
)

// IsRefusal reports an error that says the code itself was not accepted.
func IsRefusal(err error) bool {
	return errors.Is(err, ErrUnknown) || errors.Is(err, ErrUsedUp) || errors.Is(err, ErrPerUser) ||
		errors.Is(err, ErrMinOrder) || errors.Is(err, ErrNotHere)
}

// Discount is a code an admin made. Exactly one of Percent and Amount is set;
// MaxUses, PerUser and MinOrder 0 mean no limit.
type Discount struct {
	ID        int
	Code      string
	Percent   int
	Amount    int64
	Currency  string // of Amount and MinOrder; "" when both are unused
	MaxUses   int
	PerUser   int
	MinOrder  int64
	ExpiresAt *time.Time
	Enabled   bool
	Used      int // uses that are reserved or spent
	CreatedAt time.Time
}

var codeRe = regexp.MustCompile(`^[A-Z0-9_-]{2,32}$`)

// NormalizeCode is how a code is stored and compared: case does not matter,
// and Persian or Arabic digits read as Latin ones.
func NormalizeCode(code string) string {
	latin := strings.Map(func(c rune) rune {
		switch {
		case c >= '۰' && c <= '۹':
			return '0' + c - '۰'
		case c >= '٠' && c <= '٩':
			return '0' + c - '٠'
		}
		return c
	}, strings.TrimSpace(code))
	return strings.ToUpper(latin)
}

// Check refuses a code that could not be stored or would not mean anything.
func (d Discount) Check() error {
	bad := func(what string) error { return fmt.Errorf("%w: %s", pgstore.ErrInvalid, what) }
	switch {
	case !codeRe.MatchString(d.Code):
		return bad("code")
	case (d.Percent != 0) == (d.Amount != 0):
		return bad("percent or amount, not both")
	case d.Percent < 0 || d.Percent > 100:
		return bad("percent")
	case d.Amount < 0 || d.MinOrder < 0 || d.MaxUses < 0 || d.PerUser < 0:
		return bad("negative")
	case (d.Amount > 0 || d.MinOrder > 0) && d.Currency == "":
		return bad("currency")
	}
	return nil
}

// Apply returns what is to be paid for a base price and what the code gave.
// Percent results round down, nothing goes below zero, and pay + off is always
// the (non-negative) base.
func (d Discount) Apply(base int64) (pay, off int64) {
	if base <= 0 {
		return 0, 0
	}
	switch {
	case d.Percent > 0:
		off = Share(base, d.Percent)
	case d.Amount > 0:
		off = min(d.Amount, base)
	}
	return base - off, off
}

// Share is percent of amount, rounded down; percent is clamped to 0..100. It
// does not overflow for any non-negative amount.
func Share(amount int64, percent int) int64 {
	if amount <= 0 || percent <= 0 {
		return 0
	}
	p := int64(min(percent, 100))
	return amount/100*p + amount%100*p/100
}

// Order is what a code is checked against.
type Order struct {
	User     int64
	Base     int64
	Currency string
}

// allows checks a code against an order; mine is the uses the customer holds.
func (d Discount) allows(o Order, mine int, now time.Time) error {
	switch {
	case !d.Enabled || (d.ExpiresAt != nil && !d.ExpiresAt.After(now)):
		return ErrUnknown
	case (d.Amount > 0 || d.MinOrder > 0) && d.Currency != o.Currency:
		return ErrNotHere
	case o.Base < d.MinOrder:
		return ErrMinOrder
	case d.MaxUses > 0 && d.Used >= d.MaxUses:
		return ErrUsedUp
	case d.PerUser > 0 && mine >= d.PerUser:
		return ErrPerUser
	}
	return nil
}
