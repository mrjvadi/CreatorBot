// Package payments is the payment engine every product bot compiles in: the
// methods and cards of one bot, checkout, receipts, online gateways, bank-SMS
// deposits, review and the jobs. The CODE is shared; the MONEY is not: every
// bot keeps its own methods, keys and records in its own database.
//
// A product implements Orders (its orders and its own payments row) and gets
// the rest. See README.md for how it is mounted and API.md for the panel.
package payments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The method kinds that are not online gateways. A gateway's kind is its
// driver's (gateway.Info.Kind).
const (
	KindWallet = "wallet"
	KindCard   = "card"
	KindStars  = "stars"
	KindTON    = "ton"
	KindTRON   = "tron"
)

// State is where a payment is.
type State string

const (
	// Open waits for the payer: a receipt, a gateway page, an invoice.
	Open State = "open"
	// Review waits for an admin (or the auto-approve time).
	Review State = "review"
	// Held needs the owner: something does not match.
	Held State = "held"
	// Paid is settled.
	Paid State = "paid"
	// Failed closed unpaid; late proof or money can still reopen it.
	Failed State = "failed"
	// Rejected was refused by an admin.
	Rejected State = "rejected"
	// Refunded was paid and given back.
	Refunded State = "refunded"
)

// Due is what is still to pay for an order.
type Due struct {
	Amount   int64  // in the minor unit of Currency; 0 is free
	Currency string // IRT, TON, TRON, XTR …
	Title    string // for the payer and the gateway
	// Topup is money put into the wallet: the wallet cannot pay it.
	Topup bool
	// Since is when the payer's account was made (the minimum account age of a
	// method); zero means old enough.
	Since time.Time
}

// Payment is one attempt to pay an order.
type Payment struct {
	ID       int64  // the id of the product's payments row
	Order    string // the product's reference of what is being bought
	User     int64
	Kind     string // the method kind
	State    State
	Price    int64 // what the order costs, in Currency
	Currency string
	// Asked is what the payer is asked (a fee, a unique sum, stars), in
	// AskedCurrency.
	Asked         int64
	AskedCurrency string
	Title         string
	Reference     string // "photo:<unique id>", a transaction hash, a Stars charge id
	ReceiptFile   string
	ReceiptKind   string // "photo" or "document"
	// Lapsed: it had been closed and money or proof arrived afterwards.
	Lapsed bool
	// Late: it was paid and the order had closed; the money is in the wallet.
	Late       bool
	HeldReason string // a catalogue key
	MoneyIn    bool
	Test       bool
	DecidedBy  int64 // 0: the system
	DecidedAt  time.Time
	CreatedAt  time.Time
	CardID     int64
	// Code is the tracking code people see (Config.Codes).
	Code string
}

// Orders is the product's side. Every call that has a tx runs inside the
// payment's own transaction.
type Orders interface {
	// Payable locks the order and says what is still to pay for it. It fails
	// (ErrClosed, or an error of its own) when nothing can be paid.
	Payable(ctx context.Context, tx pgx.Tx, order string, user int64) (Due, error)
	// Record writes the product's own payments row. With was == "" it inserts
	// and returns the new id (0 only for a wallet payment the product keeps no
	// row of); otherwise it moves row p.ID from state was to p.State, copying
	// the reference and receipt, and returns ErrDecided if the row is no longer
	// in was (an older version of the bot decided it).
	Record(ctx context.Context, tx pgx.Tx, p Payment, was State) (int64, error)
	// Settle marks the order paid (or credits a top-up). late=true: the order
	// closed meanwhile, and Settle put the money in the wallet.
	Settle(ctx context.Context, tx pgx.Tx, p Payment) (late bool, err error)
	// Paid runs after commit, at least once; it must be idempotent: delivery
	// and messages.
	Paid(ctx context.Context, p Payment)
}

// Events are what the bot tells people.
type Events interface {
	// Submitted: a payment waits for an admin (a receipt or a hash).
	Submitted(ctx context.Context, p Payment)
	// Held: the owner must look; the payer must not pay again.
	Held(ctx context.Context, p Payment)
	// Decided: paid, rejected or failed; by is 0 for the system.
	Decided(ctx context.Context, p Payment, by int64)
	// GatewaySetup: a gateway refused the method's keys or address. Once per
	// problem.
	GatewaySetup(ctx context.Context, kind, message string)
	// Unmatched: a bank SMS that approved nothing.
	Unmatched(ctx context.Context, d Deposit)
}

var (
	ErrNotFound = errors.New("payments: not found")
	// ErrClosed: nothing can be paid for this order.
	ErrClosed = errors.New("payments: the order is not open for payment")
	// ErrNotOffered: the method is off, not ready or not for this payer.
	ErrNotOffered = errors.New("payments: this method is not available")
	// ErrState: the payment is not in a state that allows this.
	ErrState = errors.New("payments: the payment is already decided")
	// ErrDecided is Orders.Record saying the product's row moved on.
	ErrDecided = errors.New("payments: the product's payment was decided elsewhere")
	// ErrDuplicate: the receipt, hash or charge was used already.
	ErrDuplicate = errors.New("payments: this proof was already used")
	// ErrBusy: the same payment is being opened or asked about now.
	ErrBusy = errors.New("payments: please try again in a moment")
	// ErrInvalid: the input is refused.
	ErrInvalid = errors.New("payments: invalid")
	// ErrNoRoom: no card can take this amount today.
	ErrNoRoom = errors.New("payments: no card has room today")
	// ErrGateway: the provider refused or did not answer.
	ErrGateway = errors.New("payments: the gateway did not open a page")
)
