package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// AccessAdmin is the panel's own admins, audit log and user notes, kept by
// creator.
type AccessAdmin interface {
	PanelAccess(ctx context.Context, user string) (creatorv1.PanelAccess, error)
	PanelAdmins(ctx context.Context) (creatorv1.PanelAdminList, error)
	SetPanelAdmin(ctx context.Context, req creatorv1.PanelAdminSetRequest) (creatorv1.PanelAccess, error)
	PanelAudit(ctx context.Context, req creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error)
	AddPanelAudit(ctx context.Context, e creatorv1.PanelAuditEntry) error
	UserNotes(ctx context.Context, user string) (creatorv1.UserNoteList, error)
	AddUserNote(ctx context.Context, user, author, note string) (creatorv1.UserNoteList, error)
}

var _ AccessAdmin = (*Client)(nil)

func (c *Client) PanelAccess(ctx context.Context, user string) (creatorv1.PanelAccess, error) {
	return ask[creatorv1.PanelAccessRequest, creatorv1.PanelAccess](ctx, c, creatorv1.SubjAdminPanelAccess,
		creatorv1.PanelAccessRequest{Caller: c.caller, User: user})
}

func (c *Client) PanelAdmins(ctx context.Context) (creatorv1.PanelAdminList, error) {
	return ask[creatorv1.PanelAdminsRequest, creatorv1.PanelAdminList](ctx, c, creatorv1.SubjAdminPanelAdmins,
		creatorv1.PanelAdminsRequest{Caller: c.caller})
}

func (c *Client) SetPanelAdmin(ctx context.Context, req creatorv1.PanelAdminSetRequest) (creatorv1.PanelAccess, error) {
	req.Caller = c.caller
	return ask[creatorv1.PanelAdminSetRequest, creatorv1.PanelAccess](ctx, c, creatorv1.SubjAdminPanelAdminSet, req)
}

func (c *Client) PanelAudit(ctx context.Context, req creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error) {
	req.Caller = c.caller
	return ask[creatorv1.PanelAuditRequest, creatorv1.PanelAuditPage](ctx, c, creatorv1.SubjAdminPanelAudit, req)
}

func (c *Client) AddPanelAudit(ctx context.Context, e creatorv1.PanelAuditEntry) error {
	_, err := ask[creatorv1.PanelAuditAddRequest, creatorv1.PanelAccess](ctx, c, creatorv1.SubjAdminPanelAuditAdd,
		creatorv1.PanelAuditAddRequest{Caller: c.caller, Entry: e})
	return err
}

func (c *Client) UserNotes(ctx context.Context, user string) (creatorv1.UserNoteList, error) {
	return ask[creatorv1.UserNotesRequest, creatorv1.UserNoteList](ctx, c, creatorv1.SubjAdminPanelNotes,
		creatorv1.UserNotesRequest{Caller: c.caller, User: user})
}

func (c *Client) AddUserNote(ctx context.Context, user, author, note string) (creatorv1.UserNoteList, error) {
	return ask[creatorv1.UserNoteAddRequest, creatorv1.UserNoteList](ctx, c, creatorv1.SubjAdminPanelNoteAdd,
		creatorv1.UserNoteAddRequest{Caller: c.caller, User: user, Author: author, Note: note})
}
