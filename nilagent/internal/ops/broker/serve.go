package broker

import (
	"context"
	"errors"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Serve registers the two operations.
func (b *Broker) Serve(conn *natsx.Conn) error {
	if err := conn.QueueRespond(nilopsv1.SubjRun, nilopsv1.Queue, handle(b, b.Run)); err != nil {
		return err
	}
	return conn.QueueRespond(nilopsv1.SubjConfirm, nilopsv1.Queue, handle(b, b.Confirm))
}

func handle[Req any](b *Broker, fn func(context.Context, Req) (nilopsv1.Reply, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[nilopsv1.Reply](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil //nolint:nilerr // the refusal is the reply
		}
		res, err := fn(ctx, req)
		if err == nil {
			return errorsv1.Ok(res), nil
		}
		var wire *errorsv1.Error
		if !errors.As(err, &wire) {
			b.Log.Error("operation", "err", err)
			wire = errorsv1.New(errorsv1.CodeInternal, "internal error")
		}
		return errorsv1.Fail[nilopsv1.Reply](wire), nil
	}
}
