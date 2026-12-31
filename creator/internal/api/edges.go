package api

import (
	"context"
	"errors"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/domains"
)

// Edge servers: the operator's page (svc.v1.creator.admin.edge*) and what
// edged asks and reports (svc.v1.creator.edge.{nodes,report}). The registry
// lives in internal/edges; this file decides who may ask.

// Edges is the registry. Optional: without it the subjects answer
// failed_precondition.
type Edges interface {
	Fleet(ctx context.Context) (creatorv1.EdgeFleet, error)
	Add(ctx context.Context, name, place, address string) (creatorv1.EdgeServer, error)
	Join(ctx context.Context, id, code string) (creatorv1.EdgeServer, error)
	Update(ctx context.Context, r creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error)
	Remove(ctx context.Context, id string, confirm bool) (creatorv1.EdgeServer, error)
	SaveSettings(ctx context.Context, r creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error)
	Nodes(ctx context.Context, mainKey string) (creatorv1.EdgeNodes, error)
	Report(ctx context.Context, list []creatorv1.EdgeStatus) error
	Stay(ctx context.Context, instance string, stay bool) error
	SeenCertificate(c creatorv1.EdgeCertificate)
	Health(ctx context.Context) (creatorv1.EdgeHealth, error)
}

// WithEdges turns on the edge server subjects.
func (a *API) WithEdges(e Edges) *API {
	a.edges = e
	return a
}

// edgeOp runs one registry operation for a caller check.
func edgeOp[T any](ctx context.Context, a *API, check func(context.Context, creatorv1.Caller) error, c creatorv1.Caller, op string, do func(Edges) (T, error)) (T, error) {
	var zero T
	if err := check(ctx, c); err != nil {
		return zero, err
	}
	if a.edges == nil {
		return zero, because(CodeFailedPrecondition, domains.ReasonDisabled, "edge servers are not available")
	}
	out, err := do(a.edges)
	if err != nil {
		return zero, a.edgeErr(op, err)
	}
	return out, nil
}

// AdminEdges answers svc.v1.creator.admin.edges.
func (a *API) AdminEdges(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.EdgeFleet, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "list edges", func(e Edges) (creatorv1.EdgeFleet, error) { return e.Fleet(ctx) })
}

// AdminEdgeAdd answers svc.v1.creator.admin.edge.add.
func (a *API) AdminEdgeAdd(ctx context.Context, req creatorv1.EdgeAddRequest) (creatorv1.EdgeServer, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "add edge", func(e Edges) (creatorv1.EdgeServer, error) {
		return e.Add(ctx, req.Name, req.Place, req.Address)
	})
}

// AdminEdgeJoin answers svc.v1.creator.admin.edge.join.
func (a *API) AdminEdgeJoin(ctx context.Context, req creatorv1.EdgeJoinRequest) (creatorv1.EdgeServer, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "join edge", func(e Edges) (creatorv1.EdgeServer, error) { return e.Join(ctx, req.ID, req.Code) })
}

// AdminEdgeUpdate answers svc.v1.creator.admin.edge.update.
func (a *API) AdminEdgeUpdate(ctx context.Context, req creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "change edge", func(e Edges) (creatorv1.EdgeServer, error) { return e.Update(ctx, req) })
}

// AdminEdgeRemove answers svc.v1.creator.admin.edge.remove.
func (a *API) AdminEdgeRemove(ctx context.Context, req creatorv1.EdgeRemoveRequest) (creatorv1.EdgeServer, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "remove edge", func(e Edges) (creatorv1.EdgeServer, error) { return e.Remove(ctx, req.ID, req.Confirm) })
}

// AdminEdgeSettings answers svc.v1.creator.admin.edge.settings.
func (a *API) AdminEdgeSettings(ctx context.Context, req creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error) {
	return edgeOp(ctx, a, a.operator, req.Caller, "edge settings", func(e Edges) (creatorv1.EdgeSettings, error) { return e.SaveSettings(ctx, req) })
}

// EdgeNodes answers svc.v1.creator.edge.nodes. Only the edge may ask.
func (a *API) EdgeNodes(ctx context.Context, req creatorv1.EdgeNodesRequest) (creatorv1.EdgeNodes, error) {
	return edgeOp(ctx, a, a.edge, req.Caller, "edge list", func(e Edges) (creatorv1.EdgeNodes, error) { return e.Nodes(ctx, req.MainKey) })
}

// EdgeReport answers svc.v1.creator.edge.report. Only the edge may report.
func (a *API) EdgeReport(ctx context.Context, req creatorv1.EdgeReport) (creatorv1.EdgeReported, error) {
	return edgeOp(ctx, a, a.edge, req.Caller, "edge report", func(e Edges) (creatorv1.EdgeReported, error) {
		e.SeenCertificate(req.Certificate)
		return creatorv1.EdgeReported{Saved: true}, e.Report(ctx, req.Edges)
	})
}

// EdgeStay answers svc.v1.creator.edge.stay: an instance's choice, which edged
// has authenticated.
func (a *API) EdgeStay(ctx context.Context, req creatorv1.EdgeStayRequest) (creatorv1.EdgeReported, error) {
	return edgeOp(ctx, a, a.edge, req.Caller, "keep address", func(e Edges) (creatorv1.EdgeReported, error) {
		return creatorv1.EdgeReported{Saved: true}, e.Stay(ctx, req.Instance, req.Stay)
	})
}

// EdgeHealth answers svc.v1.creator.edge.health: the monitor, or an operator.
func (a *API) EdgeHealth(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.EdgeHealth, error) {
	check := func(ctx context.Context, c creatorv1.Caller) error {
		if c.ServiceID == monitorService && a.auth.Service(ctx, c.ServiceID) {
			return nil
		}
		return a.operator(ctx, c)
	}
	return edgeOp(ctx, a, check, req.Caller, "edge health", func(e Edges) (creatorv1.EdgeHealth, error) { return e.Health(ctx) })
}

// edgeErr is domainErr with the registry's own reasons.
func (a *API) edgeErr(op string, err error) error {
	f := a.domainErr(op, err)
	var out Fault
	if !errors.As(f, &out) {
		return f
	}
	switch out.Reason {
	case creatorv1.ReasonEdgeTaken:
		out.Code = CodeConflict
	case creatorv1.ReasonEdgeNotDrained, creatorv1.ReasonEdgeNotReady, creatorv1.ReasonEdgeConfirmBase:
		out.Code = CodeFailedPrecondition
	}
	return out
}
