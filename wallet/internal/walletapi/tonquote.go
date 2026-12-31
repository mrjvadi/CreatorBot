package walletapi

import (
	"context"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/tonrate"
)

// TonQuoter is the shared Toman-to-TON path (tonrate.Client in walletd).
// It reads the live rate from baseprog; no fresh rate is an error.
type TonQuoter interface {
	Quote(ctx context.Context, toman int64) (tonrate.Rate, int64, error)
}

// WithTonQuoter wires the baseprog-backed rate source. Without it every
// quote fails closed.
func (a *API) WithTonQuoter(q TonQuoter) *API { a.tonQuote = q; return a }

// ReasonNoTonRate marks a refused quote: baseprog gave no fresh rate.
const ReasonNoTonRate = "no_fresh_ton_rate"

// TonQuote answers svc.v1.wallet.ton.quote.
func (a *API) TonQuote(ctx context.Context, req walletv1.TonQuoteRequest) (walletv1.TonQuoteReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.TonQuoteReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.TonQuoteReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	allowed := append(append([]string{}, a.access.Readers...), a.access.Totals...)
	if err := requireService(req.Caller, allowed...); err != nil {
		return walletv1.TonQuoteReply{}, err
	}
	if a.tonQuote == nil {
		return walletv1.TonQuoteReply{}, because(CodeFailedPrecondition, ReasonNoTonRate,
			"no TON rate source is wired")
	}
	rate, nano, err := a.tonQuote.Quote(ctx, req.Toman)
	if err != nil {
		return walletv1.TonQuoteReply{}, because(CodeFailedPrecondition, ReasonNoTonRate,
			"no fresh TON rate from baseprog")
	}
	return walletv1.TonQuoteReply{
		Toman:        req.Toman,
		NanoTON:      nano,
		TomanPerTON:  rate.TomanPerTON,
		RateAt:       rate.UpdatedAt,
		SourceSymbol: rate.Symbol,
	}, nil
}
