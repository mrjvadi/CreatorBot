package baseprog

import (
	"context"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Responder is the part of natsx.Conn the key responder needs.
type Responder interface {
	QueueRespond(subject, queue string, h natsx.Handler) error
}

// ServeKeys answers svc.v1.panel.keys.resolve on the platform bus.
func ServeKeys(c Responder, r *Resolver) error {
	return c.QueueRespond(panelv1.SubjKeysResolve, panelv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[panelv1.ResolveRequest](body)
		if err != nil {
			return errorsv1.Fail[panelv1.ResolveReply](errorsv1.New(errorsv1.CodeInvalidArgument, "request is not valid JSON")), nil
		}
		if err := req.Validate(); err != nil {
			return errorsv1.Fail[panelv1.ResolveReply](errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
		}
		return errorsv1.Ok(r.Resolve(ctx, req.Keys)), nil
	})
}
