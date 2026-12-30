package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// VersionStateAdmin is the operator's control of which releases customers
// see (creator/v1 versionadmin.go). Separate from VersionAdmin so a console
// without it turns its routes off with 501.
type VersionStateAdmin interface {
	AdminVersionState(ctx context.Context, req creatorv1.SetVersionState) (creatorv1.VersionChanged, error)
	AdminVersionLabel(ctx context.Context, req creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error)
	AdminVersionDelete(ctx context.Context, req creatorv1.DeleteVersion) (creatorv1.VersionChanged, error)
	AdminPlanVersion(ctx context.Context, req creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error)
	AdminVersionKind(ctx context.Context, req creatorv1.SetVersionKind) (creatorv1.VersionChanged, error)
	AdminAutoFixes(ctx context.Context, req creatorv1.SetAutoFixes) (creatorv1.AutoFixesChanged, error)
}

var _ VersionStateAdmin = (*Client)(nil)

func (c *Client) AdminVersionState(ctx context.Context, req creatorv1.SetVersionState) (creatorv1.VersionChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return ask[creatorv1.SetVersionState, creatorv1.VersionChanged](ctx, c, creatorv1.SubjAdminVersionState, req)
}

func (c *Client) AdminVersionLabel(ctx context.Context, req creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return ask[creatorv1.SetVersionLabel, creatorv1.VersionChanged](ctx, c, creatorv1.SubjAdminVersionLabel, req)
}

func (c *Client) AdminVersionDelete(ctx context.Context, req creatorv1.DeleteVersion) (creatorv1.VersionChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return ask[creatorv1.DeleteVersion, creatorv1.VersionChanged](ctx, c, creatorv1.SubjAdminVersionDelete, req)
}

func (c *Client) AdminPlanVersion(ctx context.Context, req creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return ask[creatorv1.MovePlanVersion, creatorv1.VersionChanged](ctx, c, creatorv1.SubjAdminPlanVersion, req)
}

func (c *Client) AdminVersionKind(ctx context.Context, req creatorv1.SetVersionKind) (creatorv1.VersionChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	return ask[creatorv1.SetVersionKind, creatorv1.VersionChanged](ctx, c, creatorv1.SubjAdminVersionKind, req)
}

func (c *Client) AdminAutoFixes(ctx context.Context, req creatorv1.SetAutoFixes) (creatorv1.AutoFixesChanged, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.AutoFixesChanged{}, err
	}
	return ask[creatorv1.SetAutoFixes, creatorv1.AutoFixesChanged](ctx, c, creatorv1.SubjAdminProductAutoFixes, req)
}
