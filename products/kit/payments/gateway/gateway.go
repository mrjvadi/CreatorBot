// Package gateway is the contract between the payment engine (kit/payments) and
// an online payment provider. A driver knows one provider's HTTP API and
// nothing else: it holds no state, decides nothing about orders, and never
// treats what a browser or an unsigned call brought as proof.
//
// Amounts are whole toman (IRT); a driver converts at its own door.
package gateway

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Field is one input of a method's form in the panel. Labels and helps are
// catalogue keys ("pay.<kind>.<name>" and "….help"), never text.
type Field struct {
	Name     string
	Secret   bool // sealed at rest, never sent back
	Required bool
	Kind     string // "text", "number", "switch"
	Max      int    // longest text, or largest number
}

// Info describes a driver.
type Info struct {
	Kind   string // "zarinpal"; also the method's kind in the database
	Fields []Field
	// Min and Max are the provider's own limits in toman; 0 is none known.
	Min, Max int64
	// Currency is what the provider is asked in: "IRT", or "USD".
	Currency string
	// PublicAddress: it cannot work without a public https address of the bot.
	PublicAddress bool
	// Page is how long its page takes money when it does not say.
	Page time.Duration
	// MoneyBack is how long after the page's end it must still be asked fast,
	// because it returns the money of a payment nobody verified; 0 is never.
	MoneyBack time.Duration
	// WebhookOnly: it answers no question; only its signed webhook counts.
	WebhookOnly bool
	// Docs is the document the driver follows.
	Docs string
	// Unproven: its official document could not be read when the driver was
	// written; the panel warns the owner to try a small payment first.
	Unproven bool
}

// Config is a method's values by field name, secrets opened.
type Config map[string]string

// Order is a payment to open.
type Order struct {
	ID          string // ours at the provider: unique per payment and attempt
	Toman       int64
	Amount      string // decimal, in Info.Currency, when that is not IRT
	Description string
	ReturnURL   string
	WebhookURL  string
	UserID      int64
}

// Page is an opened payment.
type Page struct {
	URL       string
	Reference string    // the provider's id of it, if it gave one
	Expires   time.Time // zero: Info.Page from now
	// Asked is what the payer is asked when the provider changed it (a fee, a
	// few toman to tell transfers apart); 0 is Order.Toman.
	Asked int64
	// Kept is what Check needs later besides Reference; stored as is. No secret.
	Kept map[string]string
}

// Opened is what Check is asked about: everything stored when it was opened.
type Opened struct {
	Order     Order
	Reference string
	Asked     int64
	Kept      map[string]string
	// Named are ids the payer's return brought, newest first. They only say
	// what to ask about.
	Named []string
}

// State is the provider's word on a payment.
type State int

// Unknown is the zero value on purpose: an answer nobody understood changes nothing.
const (
	Unknown State = iota
	Waiting
	Paid
	Closed // unpaid and it can no longer be paid
	Held   // a person must look: another amount or order, or paid but not verifiable
)

// Verdict is the provider's answer, already compared with the order.
type Verdict struct {
	State     State
	Reference string // of the settled money
	MoneyIn   bool   // Waiting, but some money arrived
	Returned  bool   // Held or Closed, and the provider gives the money back
	Reason    string // for Held: a catalogue key ("pay.held.amount")
	// Toman is, in a signed webhook's word, what the provider says the order was
	// for; 0 = not said. The engine holds a signed Paid unless it is the sum asked.
	Toman   int64
	Unasked bool // the provider was not asked: there was nothing to ask with
}

// Gateway opens payments and asks about them, with one method's Config.
type Gateway interface {
	Open(ctx context.Context, o Order) (Page, error)
	// Check asks the provider and, where it needs it, verifies (settles). It is
	// idempotent: "verified before" is Paid when the amount is right.
	Check(ctx context.Context, p Opened) (Verdict, error)
}

// Webhooks is a Gateway whose calls name a payment. Named returns our order id
// (or the provider's reference). signed is true only when the call carries a
// valid signature made with this method's secret, and then v is its word.
type Webhooks interface {
	Webhook(r *http.Request, body []byte) (orderID, reference string, signed bool, v Verdict, err error)
}

// Returns is a Gateway whose return names an id Check needs.
type Returns interface {
	Named(r *http.Request) string
}

// Tester checks the credentials without moving money.
type Tester interface {
	Test(ctx context.Context) error
}

// Driver makes gateways of one kind.
type Driver interface {
	Info() Info
	// Validate checks a form; the error is a *Refused.
	Validate(c Config) error
	// TestMode reports whether c talks to the provider's sandbox.
	TestMode(c Config) bool
	New(c Config, h *http.Client) (Gateway, error)
}

// ErrUnavailable: the provider is out of reach or answered something that means nothing.
var ErrUnavailable = errors.New("gateway: unavailable")

// Refused is a definite refusal. Msg is safe for the owner and holds no credential.
type Refused struct {
	Code string
	Msg  string
	// Setup: the owner must fix the method (key, domain, address), not the payer.
	Setup bool
}

func (e *Refused) Error() string { return "gateway refused: " + e.Code + " " + e.Msg }
