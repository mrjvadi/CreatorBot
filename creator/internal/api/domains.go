package api

import (
	"context"
	"errors"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
)

// The customer's domains (svc.v1.creator.domain.*, domains) and the edge's
// questions (svc.v1.creator.edge.*). The lifecycle lives in internal/domains;
// this file decides who may ask and puts the answers on the wire.

func (a *API) domainsOn() (Domains, error) {
	if a.domains == nil || !a.domains.Enabled() {
		return nil, because(CodeFailedPrecondition, domains.ReasonDisabled, "custom domains are not enabled on this platform")
	}
	return a.domains, nil
}

// domainErr maps the domain package's refusals onto faults.
func (a *API) domainErr(op string, err error) error {
	var r *domains.Refusal
	if errors.As(err, &r) {
		switch r.Reason {
		case domains.ReasonDisabled, domains.ReasonLimit, domains.ReasonPlanNoDomains, domains.ReasonNoWebPage,
			domains.ReasonDefaultKept, domains.ReasonNotActive:
			return because(CodeFailedPrecondition, r.Reason, "%s", r.Message)
		case domains.ReasonTaken, domains.ReasonAlreadyAdded:
			return because(CodeConflict, r.Reason, "%s", r.Message)
		case domains.ReasonUnknownHost:
			return because(CodeNotFound, r.Reason, "%s", r.Message)
		default:
			return because(CodeInvalidArgument, r.Reason, "%s", r.Message)
		}
	}
	a.log.Error("domains failed", "op", op, "err", err)
	return fault(CodeInternal, "%s failed", op)
}

// planDomainLimit is the number of custom domains a plan sells, as the catalog
// shows it: the plan's own, else the platform default; zero when custom
// domains are off on this platform or the product has no web page.
func (a *API) planDomainLimit(o catalog.Offer) int {
	if a.domains == nil || !a.domains.ServesProduct(o.Product.Slug) {
		return 0
	}
	return a.domains.PlanLimit(o.Plan.MaxDomains)
}

// DomainAdd answers svc.v1.creator.domain.add.
func (a *API) DomainAdd(ctx context.Context, req creatorv1.DomainRequest) (creatorv1.Domain, error) {
	return a.domainOp(ctx, req, "add domain", func(d Domains) (domains.Domain, error) {
		return d.Add(ctx, req.Instance, req.Host)
	})
}

// DomainVerify answers svc.v1.creator.domain.verify.
func (a *API) DomainVerify(ctx context.Context, req creatorv1.DomainRequest) (creatorv1.Domain, error) {
	return a.domainOp(ctx, req, "verify domain", func(d Domains) (domains.Domain, error) {
		return d.Verify(ctx, req.Instance, req.Host)
	})
}

// DomainRemove answers svc.v1.creator.domain.remove.
func (a *API) DomainRemove(ctx context.Context, req creatorv1.DomainRequest) (creatorv1.Domain, error) {
	return a.domainOp(ctx, req, "remove domain", func(d Domains) (domains.Domain, error) {
		return d.Remove(ctx, req.Instance, req.Host)
	})
}

// DomainMain answers svc.v1.creator.domain.main: the owner picks the main
// address, the default host or one of their active custom domains.
func (a *API) DomainMain(ctx context.Context, req creatorv1.DomainRequest) (creatorv1.Domain, error) {
	return a.domainOp(ctx, req, "choose main domain", func(d Domains) (domains.Domain, error) {
		return d.Main(ctx, req.Instance, req.Host)
	})
}

func (a *API) domainOp(ctx context.Context, req creatorv1.DomainRequest, op string,
	do func(Domains) (domains.Domain, error)) (creatorv1.Domain, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Domain{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Domain{}, fault(CodeInvalidArgument, "%v", err)
	}
	svc, err := a.domainsOn()
	if err != nil {
		return creatorv1.Domain{}, err
	}
	// Only the owner may touch an instance's domains; "not yours" and "does
	// not exist" are the same answer.
	if _, err := a.owned(ctx, req.Instance, req.User); err != nil {
		return creatorv1.Domain{}, err
	}
	d, err := do(svc)
	if err != nil {
		return creatorv1.Domain{}, a.domainErr(op, err)
	}
	return a.domainView(svc, d), nil
}

// Domains answers svc.v1.creator.domains.
func (a *API) Domains(ctx context.Context, req creatorv1.InstanceRequest) (creatorv1.DomainList, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.DomainList{}, err
	}
	if req.Instance == "" {
		return creatorv1.DomainList{}, fault(CodeInvalidArgument, "instance is required")
	}
	if _, err := a.owned(ctx, req.Instance, req.User); err != nil {
		return creatorv1.DomainList{}, err
	}
	out := creatorv1.DomainList{Items: []creatorv1.Domain{}}
	if a.domains != nil {
		served, err := a.domains.Serves(ctx, req.Instance)
		if err != nil {
			return creatorv1.DomainList{}, a.domainErr("domain support", err)
		}
		if !served {
			out.Unsupported = true
			return out, nil
		}
	}
	if a.domains == nil || !a.domains.Enabled() {
		out.Disabled = true
		return out, nil
	}
	list, err := a.domains.List(ctx, req.Instance)
	if err != nil {
		return creatorv1.DomainList{}, a.domainErr("list domains", err)
	}
	for _, d := range list {
		out.Items = append(out.Items, a.domainView(a.domains, d))
	}
	if out.Limit, out.Used, err = a.domains.Quota(ctx, req.Instance); err != nil {
		return creatorv1.DomainList{}, a.domainErr("domain quota", err)
	}
	return out, nil
}

func (a *API) domainView(svc Domains, d domains.Domain) creatorv1.Domain {
	v := creatorv1.Domain{
		Host: d.Host, Instance: d.Instance, Kind: d.Kind, State: d.State, Canonical: d.Canonical, Preferred: d.Preferred,
		Failure: d.Failure, CheckedAt: d.CheckedAt, VerifiedAt: d.VerifiedAt, CreatedAt: d.CreatedAt,
	}
	if d.Kind == domains.KindCustom {
		v.TXTName = domains.VerifyPrefix + d.Host
		v.TXTValue = d.TXTValue
		v.Target = svc.EdgeTarget()
	}
	return v
}

// EdgeAllow answers svc.v1.creator.edge.allow. Only the edge may ask.
func (a *API) EdgeAllow(ctx context.Context, req creatorv1.EdgeHostRequest) (creatorv1.EdgeAllow, error) {
	if err := a.edge(ctx, req.Caller); err != nil {
		return creatorv1.EdgeAllow{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.EdgeAllow{}, fault(CodeInvalidArgument, "%v", err)
	}
	if a.domains == nil {
		return creatorv1.EdgeAllow{}, nil
	}
	return creatorv1.EdgeAllow{Allowed: a.domains.Allow(ctx, req.Host)}, nil
}

// EdgeRoute answers svc.v1.creator.edge.route. Only the edge may ask.
func (a *API) EdgeRoute(ctx context.Context, req creatorv1.EdgeHostRequest) (creatorv1.EdgeRoute, error) {
	if err := a.edge(ctx, req.Caller); err != nil {
		return creatorv1.EdgeRoute{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.EdgeRoute{}, fault(CodeInvalidArgument, "%v", err)
	}
	if a.domains == nil {
		return creatorv1.EdgeRoute{Host: req.Host}, nil
	}
	r, err := a.domains.Route(ctx, req.Host)
	if err != nil {
		return creatorv1.EdgeRoute{}, a.domainErr("route", err)
	}
	return creatorv1.EdgeRoute{
		Found: r.Found, Host: r.Host, Instance: r.Instance, Server: r.Server,
		Upstream: r.Upstream, Canonical: r.Canonical,
	}, nil
}
