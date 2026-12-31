package main

import (
	"context"
	"errors"
	"log/slog"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/wallet/internal/walletapi"
)

// serveV1 registers the wallet's own contract, `svc.v1.wallet.*`.
//
// It runs alongside the legacy `pay.*` surface rather than replacing it. Both
// answer from the same ledger, so a caller can move one request at a time
// instead of the whole platform cutting over at once — which is the only way a
// migration of six live services is going to happen without an outage.
func serveV1(conn *natsx.Conn, api *walletapi.API, log *slog.Logger) error {
	registrations := []struct {
		subject string
		handler natsx.Handler
	}{
		{walletv1.SubjBalance, handle(api.Balance)},
		{walletv1.SubjOpen, handle(api.Open)},
		{walletv1.SubjPay, handle(api.Pay)},
		{walletv1.SubjTransfer, handle(api.Transfer)},
		{walletv1.SubjHold, handle(api.Hold)},
		{walletv1.SubjCapture, handle(api.Capture)},
		{walletv1.SubjRelease, handle(api.Release)},
		{walletv1.SubjStatement, handle(api.Statement)},
		{walletv1.SubjP2P, handle(api.P2P)},
		{walletv1.SubjLimits, handle(api.Limits)},
		{walletv1.SubjTonQuote, handle(api.TonQuote)},
		{walletv1.SubjNoticesClaim, handle(api.NoticesClaim)},
		{walletv1.SubjNoticesAck, handle(api.NoticesAck)},
		{walletv1.SubjWithdrawRequest, handle(api.WithdrawRequest)},
		{walletv1.SubjWithdrawals, handle(api.Withdrawals)},
		{walletv1.SubjWithdrawCancel, handle(api.WithdrawCancel)},
		{walletv1.SubjAdminWithdrawals, handle(api.AdminWithdrawals)},
		{walletv1.SubjAdminWithdrawClaim, handle(api.AdminWithdrawClaim)},
		{walletv1.SubjAdminWithdrawDecide, handle(api.AdminWithdrawDecide)},
		{walletv1.SubjAdminWithdrawTotals, handle(api.AdminWithdrawTotals)},
		{walletv1.SubjAdminFinanceOverview, handle(api.AdminFinanceOverview)},
		{walletv1.SubjAdminLedger, handle(api.AdminLedger)},
		{walletv1.SubjAdminLedgerTx, handle(api.AdminLedgerTx)},
		{walletv1.SubjAdminRefund, handle(api.AdminRefund)},
	}

	for _, r := range registrations {
		if err := conn.QueueRespond(r.subject, walletv1.SubjQueue, r.handler); err != nil {
			return err
		}
		log.Info("serving", "subject", r.subject, "queue", walletv1.SubjQueue)
	}
	return nil
}

// The envelope every v1 handler answers with is errorsv1.Reply: the result, or
// an error carrying a stable code. It lives in platform-contracts rather than
// here because the caller has to decode the same shape, and two structs that
// merely look alike in two repositories are two structs that will eventually
// differ by a json tag.
//
// A code rather than a message, because a caller has to be able to tell
// "insufficient funds" from "the wallet is broken" without matching on text.
// That distinction was what botpay's numeric codes existed for, and it is the
// one part of that design worth keeping.

// handle turns a typed handler into a transport handler: decode, call, encode.
//
// A decode failure is answered rather than dropped. A caller waiting on
// request-reply would otherwise sit until its timeout, turning a clear "your
// message was malformed" into an ambiguous silence.
func handle[Req any, Res any](fn func(context.Context, Req) (Res, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil
		}
		res, err := fn(ctx, req)
		if err != nil {
			return errorsv1.Fail[Res](toWireError(err)), nil
		}
		return errorsv1.Ok(res), nil
	}
}

// toWireError maps the API's fault codes onto the ecosystem's error contract,
// so every service's failures read the same way.
func toWireError(err error) *errorsv1.Error {
	var f walletapi.Fault
	if !asFault(err, &f) {
		return errorsv1.New(errorsv1.CodeInternal, "internal error")
	}

	code := map[string]errorsv1.Code{
		walletapi.CodeUnauthenticated:    errorsv1.CodeUnauthenticated,
		walletapi.CodePermissionDenied:   errorsv1.CodePermissionDenied,
		walletapi.CodeInvalidArgument:    errorsv1.CodeInvalidArgument,
		walletapi.CodeFailedPrecondition: errorsv1.CodeFailedPrecondition,
		walletapi.CodeNotFound:           errorsv1.CodeNotFound,
		walletapi.CodeConflict:           errorsv1.CodeConflict,
	}[f.Code]
	if code == "" {
		code = errorsv1.CodeInternal
	}

	// An internal failure's detail stays in the logs. Whoever asked does not
	// need to know which query failed, and an unauthorized caller especially
	// should not be told why. The reason goes with it: there is nothing stable
	// to say about a failure the wallet itself did not expect.
	if code == errorsv1.CodeInternal {
		return errorsv1.New(code, "internal error")
	}
	out := errorsv1.New(code, f.Message)
	if f.Reason != "" {
		out = out.WithReason(f.Reason)
	}
	return out
}

// asFault is errors.As specialised for the API's fault type.
func asFault(err error, target *walletapi.Fault) bool { return errors.As(err, target) }
