package console

import (
	"context"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// AI is the hub's side of aigate: the operator's prices and use, and an
// owner's switch for one bot. It is a separate interface (like
// WithdrawalAdmin) so a console without it shows AI as not running instead of
// failing to compile.
//
// The actor and the owner come from the hub's session, never from a body.
type AI interface {
	AIModels(ctx context.Context, actor int64) (aiv1.ModelsReply, error)
	AIModelSave(ctx context.Context, actor int64, m aiv1.Model) (aiv1.ModelsReply, error)
	AISettings(ctx context.Context, actor int64) (aiv1.SettingsReply, error)
	AISettingsSave(ctx context.Context, actor int64, s aiv1.Settings, newRate bool) (aiv1.SettingsReply, error)
	AIUsage(ctx context.Context, actor int64, days, limit int) (aiv1.UsageReply, error)
	AIOwnerStatus(ctx context.Context, o aiv1.Owner) (aiv1.StatusReply, error)
	AIOwnerSet(ctx context.Context, req aiv1.OwnerSetRequest) (aiv1.OwnerSetReply, error)
}

var _ AI = (*Client)(nil)

// askAI is one aigate request: checked, then sent with the contract's timeout.
func askAI[Req validated, Res any](ctx context.Context, c *Client, subject string, req Req) (Res, error) {
	if err := req.Validate(); err != nil {
		var zero Res
		return zero, err
	}
	ctx, cancel := context.WithTimeout(ctx, aiv1.QueryTimeout)
	defer cancel()
	return natsx.Request[Req, Res](ctx, c.conn, subject, req)
}

// AIModels lists the model aliases.
func (c *Client) AIModels(ctx context.Context, actor int64) (aiv1.ModelsReply, error) {
	return askAI[aiv1.ModelsRequest, aiv1.ModelsReply](ctx, c, aiv1.SubjAdminModels, aiv1.ModelsRequest{Admin: aiv1.Admin{Actor: actor}})
}

// AIModelSave creates or replaces an alias.
func (c *Client) AIModelSave(ctx context.Context, actor int64, m aiv1.Model) (aiv1.ModelsReply, error) {
	return askAI[aiv1.ModelSaveRequest, aiv1.ModelsReply](ctx, c, aiv1.SubjAdminModelSave,
		aiv1.ModelSaveRequest{Admin: aiv1.Admin{Actor: actor}, Model: m})
}

// AISettings reads the operator's settings.
func (c *Client) AISettings(ctx context.Context, actor int64) (aiv1.SettingsReply, error) {
	return askAI[aiv1.SettingsRequest, aiv1.SettingsReply](ctx, c, aiv1.SubjAdminSettings, aiv1.SettingsRequest{Admin: aiv1.Admin{Actor: actor}})
}

// AISettingsSave replaces the settings.
func (c *Client) AISettingsSave(ctx context.Context, actor int64, s aiv1.Settings, newRate bool) (aiv1.SettingsReply, error) {
	return askAI[aiv1.SettingsSaveRequest, aiv1.SettingsReply](ctx, c, aiv1.SubjAdminSettingsSave,
		aiv1.SettingsSaveRequest{Admin: aiv1.Admin{Actor: actor}, Settings: s, NewRate: newRate})
}

// AIUsage totals use by customer.
func (c *Client) AIUsage(ctx context.Context, actor int64, days, limit int) (aiv1.UsageReply, error) {
	return askAI[aiv1.UsageRequest, aiv1.UsageReply](ctx, c, aiv1.SubjAdminUsage,
		aiv1.UsageRequest{Admin: aiv1.Admin{Actor: actor}, Days: days, Limit: limit})
}

// AIOwnerStatus is AI as one owned bot has it.
func (c *Client) AIOwnerStatus(ctx context.Context, o aiv1.Owner) (aiv1.StatusReply, error) {
	return askAI[aiv1.OwnerStatusRequest, aiv1.StatusReply](ctx, c, aiv1.SubjOwnerStatus, aiv1.OwnerStatusRequest{Owner: o})
}

// AIOwnerSet is the owner's switch. A reply with InstanceKey carries a secret.
func (c *Client) AIOwnerSet(ctx context.Context, req aiv1.OwnerSetRequest) (aiv1.OwnerSetReply, error) {
	return askAI[aiv1.OwnerSetRequest, aiv1.OwnerSetReply](ctx, c, aiv1.SubjOwnerSet, req)
}
