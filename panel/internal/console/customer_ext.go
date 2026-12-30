package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Renewals is the customer's control over automatic renewal. It is a separate
// interface so a console implementation (or a test fake) that does not offer it
// simply turns the two routes off; the hub asks with a type assertion.
type Renewals interface {
	RenewalCancel(ctx context.Context, user, instance string) (creatorv1.Instance, error)
	RenewalResume(ctx context.Context, user, instance string) (creatorv1.Instance, error)
}

var _ Renewals = (*Client)(nil)

func (c *Client) renewal(ctx context.Context, subject, user, instance string) (creatorv1.Instance, error) {
	req := creatorv1.RenewalRequest{Caller: c.caller, User: user, Instance: instance}
	if err := req.Validate(); err != nil {
		return creatorv1.Instance{}, err
	}
	return ask[creatorv1.RenewalRequest, creatorv1.Instance](ctx, c, subject, req)
}

// RenewalCancel stops the instance renewing itself; it keeps running to the end
// of the term already paid. Creator refuses with reason term_over or
// not_renewable.
func (c *Client) RenewalCancel(ctx context.Context, user, instance string) (creatorv1.Instance, error) {
	return c.renewal(ctx, creatorv1.SubjRenewalCancel, user, instance)
}

// RenewalResume undoes a cancellation while the paid term is still running.
func (c *Client) RenewalResume(ctx context.Context, user, instance string) (creatorv1.Instance, error) {
	return c.renewal(ctx, creatorv1.SubjRenewalResume, user, instance)
}

// CustomerVersions allows an authenticated owner to choose a bot release.
type CustomerVersions interface {
	InstanceVersions(ctx context.Context, user, instance string, platformAdmin bool) (creatorv1.InstanceVersions, error)
	SetInstanceVersion(ctx context.Context, user, instance, version, key string, platformAdmin bool) (creatorv1.InstanceVersions, error)
}

var _ CustomerVersions = (*Client)(nil)

// platformAdmin only lets an admin who owns the bot see and install dev
// releases; creator ignores it for anyone else.
func (c *Client) InstanceVersions(ctx context.Context, user, instance string, platformAdmin bool) (creatorv1.InstanceVersions, error) {
	req := creatorv1.InstanceRequest{Caller: c.caller, User: user, Instance: instance, PlatformAdmin: platformAdmin}
	return ask[creatorv1.InstanceRequest, creatorv1.InstanceVersions](ctx, c, creatorv1.SubjInstanceVersions, req)
}

func (c *Client) SetInstanceVersion(ctx context.Context, user, instance, version, key string, platformAdmin bool) (creatorv1.InstanceVersions, error) {
	req := creatorv1.SetInstanceVersion{Caller: c.caller, User: user, Instance: instance, VersionID: version, Key: key, PlatformAdmin: platformAdmin}
	if err := req.Validate(); err != nil {
		return creatorv1.InstanceVersions{}, err
	}
	return ask[creatorv1.SetInstanceVersion, creatorv1.InstanceVersions](ctx, c, creatorv1.SubjInstanceVersionSet, req)
}

// CustomerToken is «تعویض ربات»: the owner runs their bot under another
// Telegram token. A separate interface, like Renewals, so a console that does
// not offer it simply turns the routes off. The token is a secret: nothing here
// logs it, and creator answers without it.
type CustomerToken interface {
	InstanceToken(ctx context.Context, user, instance string) (creatorv1.InstanceToken, error)
	SetInstanceToken(ctx context.Context, user, instance, token, username, key string) (creatorv1.InstanceToken, error)
}

var _ CustomerToken = (*Client)(nil)

func (c *Client) InstanceToken(ctx context.Context, user, instance string) (creatorv1.InstanceToken, error) {
	req := creatorv1.InstanceRequest{Caller: c.caller, User: user, Instance: instance}
	return ask[creatorv1.InstanceRequest, creatorv1.InstanceToken](ctx, c, creatorv1.SubjInstanceToken, req)
}

func (c *Client) SetInstanceToken(ctx context.Context, user, instance, token, username, key string) (creatorv1.InstanceToken, error) {
	req := creatorv1.SetInstanceToken{Caller: c.caller, User: user, Instance: instance, Token: token, Username: username, Key: key}
	if err := req.Validate(); err != nil { // never carries the token
		return creatorv1.InstanceToken{}, err
	}
	return ask[creatorv1.SetInstanceToken, creatorv1.InstanceToken](ctx, c, creatorv1.SubjInstanceTokenSet, req)
}
