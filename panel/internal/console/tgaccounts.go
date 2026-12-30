package console

import (
	"context"
	"errors"
	"time"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// TGAccountAdmin is the owner's side of tgagent: the Telegram USER accounts
// the platform holds. A separate interface (like WithdrawalAdmin) so a console
// without it turns the routes off with 501.
//
// Every method takes the actor — the owner's Telegram id from the hub's
// session — and the client puts it, and the panel's service identity, on the
// request. Nothing a browser sent can name the actor.
//
// The login methods carry secrets (api_hash, phone, code, password). They are
// passed through to the subject and kept nowhere: not in a field, not in a log.
type TGAccountAdmin interface {
	TGAccounts(ctx context.Context, actor int64) (tgagentv1.AccountsReply, error)
	TGAccount(ctx context.Context, actor int64, name string) (tgagentv1.AccountReply, error)
	TGTest(ctx context.Context, actor int64, name string) (tgagentv1.TestReply, error)
	TGRemove(ctx context.Context, actor int64, name, confirm string, localOnly bool) (tgagentv1.RemoveReply, error)
	TGPolicyGet(ctx context.Context, actor int64, name string) (tgagentv1.PolicyGetReply, error)
	TGPolicySet(ctx context.Context, actor int64, name string, p tgagentv1.Policy) (tgagentv1.PolicyGetReply, error)
	TGAudit(ctx context.Context, actor int64, name string, limit, offset int) (tgagentv1.AuditReply, error)

	TGLoginStart(ctx context.Context, actor int64, in TGLoginStart) (tgagentv1.LoginReply, error)
	// TGLoginStep runs one of phone, code, password, qr, cancel.
	TGLoginStep(ctx context.Context, actor int64, step string, in TGLoginStep) (tgagentv1.LoginReply, error)
}

// TGLoginStart begins adding an account. APIHash is a secret.
type TGLoginStart struct {
	Name, APIHash, Proxy, Method string
	APIID                        int
	// Tags are tag ids the account gets when the login completes (optional).
	Tags []string
}

// TGLoginStep is a later step of a flow. Phone, Code and Password are secrets;
// only the one the step needs is set.
type TGLoginStep struct {
	FlowID, Phone, Code, Password string
}

// The login steps the hub may ask for.
const (
	TGStepPhone    = "phone"
	TGStepCode     = "code"
	TGStepPassword = "password"
	TGStepQR       = "qr"
	TGStepCancel   = "cancel"
)

var _ TGAccountAdmin = (*Client)(nil)

const (
	tgQuick = 12 * time.Second // reads and policy writes
	tgSlow  = 30 * time.Second // test and login steps talk to Telegram (the daemon's budget is 20s)
)

func (c *Client) tgAdmin(actor int64) tgagentv1.Admin {
	return tgagentv1.Admin{Caller: tgagentv1.Caller{ServiceID: c.caller.ServiceID, ServiceKey: c.caller.ServiceKey}, Actor: actor}
}

func tgAsk[Req, Res any](ctx context.Context, c *Client, d time.Duration, subject string, req Req) (Res, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return natsx.Request[Req, Res](ctx, c.conn, subject, req)
}

func (c *Client) TGAccounts(ctx context.Context, actor int64) (tgagentv1.AccountsReply, error) {
	req := tgagentv1.AccountsRequest{Admin: c.tgAdmin(actor)}
	if err := req.Validate(); err != nil {
		return tgagentv1.AccountsReply{}, err
	}
	return tgAsk[tgagentv1.AccountsRequest, tgagentv1.AccountsReply](ctx, c, tgQuick, tgagentv1.SubjAdminAccounts, req)
}

func (c *Client) TGAccount(ctx context.Context, actor int64, name string) (tgagentv1.AccountReply, error) {
	req := tgagentv1.AccountRequest{Admin: c.tgAdmin(actor), Name: name}
	if err := req.Validate(); err != nil {
		return tgagentv1.AccountReply{}, err
	}
	return tgAsk[tgagentv1.AccountRequest, tgagentv1.AccountReply](ctx, c, tgQuick, tgagentv1.SubjAdminAccount, req)
}

func (c *Client) TGTest(ctx context.Context, actor int64, name string) (tgagentv1.TestReply, error) {
	req := tgagentv1.AccountRequest{Admin: c.tgAdmin(actor), Name: name}
	if err := req.Validate(); err != nil {
		return tgagentv1.TestReply{}, err
	}
	return tgAsk[tgagentv1.AccountRequest, tgagentv1.TestReply](ctx, c, tgSlow, tgagentv1.SubjAdminTest, req)
}

func (c *Client) TGRemove(ctx context.Context, actor int64, name, confirm string, localOnly bool) (tgagentv1.RemoveReply, error) {
	req := tgagentv1.RemoveRequest{Admin: c.tgAdmin(actor), Name: name, Confirm: confirm, LocalOnly: localOnly}
	if err := req.Validate(); err != nil {
		return tgagentv1.RemoveReply{}, err
	}
	return tgAsk[tgagentv1.RemoveRequest, tgagentv1.RemoveReply](ctx, c, tgSlow, tgagentv1.SubjAdminRemove, req)
}

func (c *Client) TGPolicyGet(ctx context.Context, actor int64, name string) (tgagentv1.PolicyGetReply, error) {
	req := tgagentv1.AccountRequest{Admin: c.tgAdmin(actor), Name: name}
	if err := req.Validate(); err != nil {
		return tgagentv1.PolicyGetReply{}, err
	}
	return tgAsk[tgagentv1.AccountRequest, tgagentv1.PolicyGetReply](ctx, c, tgQuick, tgagentv1.SubjAdminPolicyGet, req)
}

// TGPolicySet replaces the policy; the daemon answers with the stored one
// (the contract has no separate reply type, the daemon returns PolicyGetReply).
func (c *Client) TGPolicySet(ctx context.Context, actor int64, name string, p tgagentv1.Policy) (tgagentv1.PolicyGetReply, error) {
	req := tgagentv1.PolicySetRequest{Admin: c.tgAdmin(actor), Name: name, Policy: p}
	if err := req.Validate(); err != nil {
		return tgagentv1.PolicyGetReply{}, err
	}
	return tgAsk[tgagentv1.PolicySetRequest, tgagentv1.PolicyGetReply](ctx, c, tgQuick, tgagentv1.SubjAdminPolicySet, req)
}

func (c *Client) TGAudit(ctx context.Context, actor int64, name string, limit, offset int) (tgagentv1.AuditReply, error) {
	req := tgagentv1.AuditRequest{Admin: c.tgAdmin(actor), Name: name, Limit: limit, Offset: offset}
	if err := req.Validate(); err != nil {
		return tgagentv1.AuditReply{}, err
	}
	return tgAsk[tgagentv1.AuditRequest, tgagentv1.AuditReply](ctx, c, tgQuick, tgagentv1.SubjAdminAudit, req)
}

func (c *Client) TGLoginStart(ctx context.Context, actor int64, in TGLoginStart) (tgagentv1.LoginReply, error) {
	req := tgagentv1.LoginStartRequest{Admin: c.tgAdmin(actor), Name: in.Name, APIID: in.APIID, APIHash: in.APIHash, Proxy: in.Proxy, Method: in.Method, Tags: in.Tags}
	if err := req.Validate(); err != nil {
		return tgagentv1.LoginReply{}, err
	}
	return tgAsk[tgagentv1.LoginStartRequest, tgagentv1.LoginReply](ctx, c, tgSlow, tgagentv1.SubjAdminLoginStart, req)
}

func (c *Client) TGLoginStep(ctx context.Context, actor int64, step string, in TGLoginStep) (tgagentv1.LoginReply, error) {
	subject := map[string]string{
		TGStepPhone: tgagentv1.SubjAdminLoginPhone, TGStepCode: tgagentv1.SubjAdminLoginCode,
		TGStepPassword: tgagentv1.SubjAdminLoginPassword, TGStepQR: tgagentv1.SubjAdminLoginQR,
		TGStepCancel: tgagentv1.SubjAdminLoginCancel,
	}[step]
	req := tgagentv1.LoginStepRequest{Admin: c.tgAdmin(actor), FlowID: in.FlowID, Phone: in.Phone, Code: in.Code, Password: in.Password}
	if subject == "" {
		return tgagentv1.LoginReply{}, errUnknownStep
	}
	if err := req.Validate(); err != nil {
		return tgagentv1.LoginReply{}, err
	}
	return tgAsk[tgagentv1.LoginStepRequest, tgagentv1.LoginReply](ctx, c, tgSlow, subject, req)
}

var errUnknownStep = errors.New("console: unknown login step")

// ── tags (additive, 2026-12-09) ────────────────────────────────────────────

// TGTagAdmin is the owner's tag management. A separate interface from
// TGAccountAdmin so a console that predates tags keeps compiling and the tag
// routes answer 501 for it.
type TGTagAdmin interface {
	TGTags(ctx context.Context, actor int64) (tgagentv1.TagsReply, error)
	TGTagSave(ctx context.Context, actor int64, in TGTagSave) (tgagentv1.TagReply, error)
	TGTagDelete(ctx context.Context, actor int64, id string, version int) (tgagentv1.TagDeleteReply, error)
	TGAccountTags(ctx context.Context, actor int64, accounts, add, remove []string) (tgagentv1.AccountTagsReply, error)
	TGJoinRetry(ctx context.Context, actor int64, tagID string, chatID int64, account string) (tgagentv1.JoinRetryReply, error)
}

// TGTagSave creates (ID empty) or replaces a tag.
type TGTagSave struct {
	ID      string
	Version int
	Name    string
	Policy  tgagentv1.Policy
	Groups  []tgagentv1.TagGroup
}

var _ TGTagAdmin = (*Client)(nil)

func (c *Client) TGTags(ctx context.Context, actor int64) (tgagentv1.TagsReply, error) {
	req := tgagentv1.TagsRequest{Admin: c.tgAdmin(actor)}
	if err := req.Validate(); err != nil {
		return tgagentv1.TagsReply{}, err
	}
	return tgAsk[tgagentv1.TagsRequest, tgagentv1.TagsReply](ctx, c, tgQuick, tgagentv1.SubjAdminTags, req)
}

func (c *Client) TGTagSave(ctx context.Context, actor int64, in TGTagSave) (tgagentv1.TagReply, error) {
	req := tgagentv1.TagSaveRequest{Admin: c.tgAdmin(actor), ID: in.ID, Version: in.Version, Name: in.Name, Policy: in.Policy, Groups: in.Groups}
	if err := req.Validate(); err != nil {
		return tgagentv1.TagReply{}, err
	}
	return tgAsk[tgagentv1.TagSaveRequest, tgagentv1.TagReply](ctx, c, tgQuick, tgagentv1.SubjAdminTagSave, req)
}

func (c *Client) TGTagDelete(ctx context.Context, actor int64, id string, version int) (tgagentv1.TagDeleteReply, error) {
	req := tgagentv1.TagDeleteRequest{Admin: c.tgAdmin(actor), ID: id, Version: version}
	if err := req.Validate(); err != nil {
		return tgagentv1.TagDeleteReply{}, err
	}
	return tgAsk[tgagentv1.TagDeleteRequest, tgagentv1.TagDeleteReply](ctx, c, tgQuick, tgagentv1.SubjAdminTagDelete, req)
}

func (c *Client) TGAccountTags(ctx context.Context, actor int64, accounts, add, remove []string) (tgagentv1.AccountTagsReply, error) {
	req := tgagentv1.AccountTagsRequest{Admin: c.tgAdmin(actor), Accounts: accounts, Add: add, Remove: remove}
	if err := req.Validate(); err != nil {
		return tgagentv1.AccountTagsReply{}, err
	}
	return tgAsk[tgagentv1.AccountTagsRequest, tgagentv1.AccountTagsReply](ctx, c, tgQuick, tgagentv1.SubjAdminAccountTags, req)
}

func (c *Client) TGJoinRetry(ctx context.Context, actor int64, tagID string, chatID int64, account string) (tgagentv1.JoinRetryReply, error) {
	req := tgagentv1.JoinRetryRequest{Admin: c.tgAdmin(actor), TagID: tagID, ChatID: chatID, Account: account}
	if err := req.Validate(); err != nil {
		return tgagentv1.JoinRetryReply{}, err
	}
	return tgAsk[tgagentv1.JoinRetryRequest, tgagentv1.JoinRetryReply](ctx, c, tgQuick, tgagentv1.SubjAdminJoinRetry, req)
}
