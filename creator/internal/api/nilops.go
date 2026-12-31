package api

import (
	"context"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

const (
	// nilopsService is the broker of the agent's management (nilagent/SPEC-4.md).
	// It is not an operator: the handlers it may use name it themselves, so
	// credit, settings, access and deployment stay closed to it here as well as
	// on the bus.
	nilopsService = "nilops"
	// nilopsAudit starts every audit action it may write.
	nilopsAudit = "nil."
)

func (a *API) isNilops(ctx context.Context, c creatorv1.Caller) bool {
	return c.ServiceID == nilopsService && a.auth.Service(ctx, c.ServiceID)
}

// nilopsOr admits the broker, else asks check.
func (a *API) nilopsOr(ctx context.Context, c creatorv1.Caller, check func(context.Context, creatorv1.Caller) error) error {
	if a.isNilops(ctx, c) {
		return nil
	}
	return check(ctx, c)
}

// auditor is who may write the audit entry e.
func (a *API) auditor(ctx context.Context, c creatorv1.Caller, e creatorv1.PanelAuditEntry) error {
	if a.isNilops(ctx, c) && !strings.HasPrefix(e.Action, nilopsAudit) {
		return fault(CodePermissionDenied, "caller %q writes only its own actions", c.ServiceID)
	}
	return a.nilopsOr(ctx, c, a.operator)
}
