package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// The panel's admins, audit log and user notes. Only the hub asks.

const (
	auditDefaultLimit = 50
	auditMaxLimit     = 200
	auditMaxState     = 4096
	noteMaxRunes      = 2000
)

// accessStore is what these need; the Postgres store has it.
type accessStore interface {
	PanelPermissions(ctx context.Context, user string) ([]string, error)
	PanelAdmins(ctx context.Context) ([]creatorv1.PanelAdmin, error)
	SetPanelAdmin(ctx context.Context, r creatorv1.PanelAdminSetRequest) error
	AddPanelAudit(ctx context.Context, e creatorv1.PanelAuditEntry) error
	PanelAudit(ctx context.Context, f creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error)
	UserNotes(ctx context.Context, user string) ([]creatorv1.UserNote, error)
	AddUserNote(ctx context.Context, user, author, note string) error
}

func (a *API) access(ctx context.Context, c creatorv1.Caller) (accessStore, error) {
	if err := a.operator(ctx, c); err != nil {
		return nil, err
	}
	return a.accessTables()
}

func (a *API) accessTables() (accessStore, error) {
	s, ok := a.store.(accessStore)
	if !ok {
		return nil, fault(CodeInternal, "this store has no panel access tables")
	}
	return s, nil
}

func (a *API) AdminPanelAccess(ctx context.Context, req creatorv1.PanelAccessRequest) (creatorv1.PanelAccess, error) {
	out := creatorv1.PanelAccess{Permissions: []string{}}
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	if !telegramUserID(req.User) {
		return out, fault(CodeInvalidArgument, "a user is required")
	}
	perms, err := s.PanelPermissions(ctx, req.User)
	if err != nil {
		return out, a.storeErr("read panel access", err)
	}
	out.Permissions = append(out.Permissions, perms...)
	return out, nil
}

func (a *API) AdminPanelAdmins(ctx context.Context, req creatorv1.PanelAdminsRequest) (creatorv1.PanelAdminList, error) {
	out := creatorv1.PanelAdminList{Items: []creatorv1.PanelAdmin{}}
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	items, err := s.PanelAdmins(ctx)
	if err != nil {
		return out, a.storeErr("list panel admins", err)
	}
	out.Items = append(out.Items, items...)
	return out, nil
}

func (a *API) AdminPanelAdminSet(ctx context.Context, req creatorv1.PanelAdminSetRequest) (creatorv1.PanelAccess, error) {
	out := creatorv1.PanelAccess{Permissions: []string{}}
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	if !telegramUserID(req.User) || !telegramUserID(req.Actor) || !creatorv1.ValidPanelPermissions(req.Permissions) {
		return out, fault(CodeInvalidArgument, "a user, an actor and known permissions are required")
	}
	err = s.SetPanelAdmin(ctx, req)
	if errors.Is(err, store.ErrNotAllowed) {
		return out, fault(CodePermissionDenied, "you cannot change a permission you do not hold")
	}
	if err != nil {
		return out, a.storeErr("set panel admin", err)
	}
	if !req.Remove {
		out.Permissions = append(out.Permissions, req.Permissions...)
	}
	return out, nil
}

func (a *API) AdminPanelAuditAdd(ctx context.Context, req creatorv1.PanelAuditAddRequest) (creatorv1.PanelAccess, error) {
	out := creatorv1.PanelAccess{Permissions: []string{}}
	e := req.Entry
	if err := a.auditor(ctx, req.Caller, e); err != nil {
		return out, err
	}
	s, err := a.accessTables()
	if err != nil {
		return out, err
	}
	if !telegramUserID(e.Actor) || strings.TrimSpace(e.Action) == "" || len(e.Action) > 200 || len(e.Target) > 300 ||
		!auditState(e.Before) || !auditState(e.After) {
		return out, fault(CodeInvalidArgument, "an actor and an action are required")
	}
	if err := s.AddPanelAudit(ctx, e); err != nil {
		return out, a.storeErr("add audit entry", err)
	}
	return out, nil
}

func auditState(m json.RawMessage) bool {
	return len(m) == 0 || len(m) <= auditMaxState && json.Valid(m)
}

func (a *API) AdminPanelAudit(ctx context.Context, req creatorv1.PanelAuditRequest) (creatorv1.PanelAuditPage, error) {
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return creatorv1.PanelAuditPage{}, err
	}
	if req.Limit <= 0 {
		req.Limit = auditDefaultLimit
	}
	req.Limit = min(req.Limit, auditMaxLimit)
	page, err := s.PanelAudit(ctx, req)
	if err != nil {
		return creatorv1.PanelAuditPage{}, a.storeErr("read audit", err)
	}
	return page, nil
}

func (a *API) AdminUserNotes(ctx context.Context, req creatorv1.UserNotesRequest) (creatorv1.UserNoteList, error) {
	out := creatorv1.UserNoteList{Items: []creatorv1.UserNote{}}
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	if !telegramUserID(req.User) {
		return out, fault(CodeInvalidArgument, "a user is required")
	}
	items, err := s.UserNotes(ctx, req.User)
	if err != nil {
		return out, a.storeErr("list notes", err)
	}
	out.Items = append(out.Items, items...)
	return out, nil
}

func (a *API) AdminUserNoteAdd(ctx context.Context, req creatorv1.UserNoteAddRequest) (creatorv1.UserNoteList, error) {
	s, err := a.access(ctx, req.Caller)
	if err != nil {
		return creatorv1.UserNoteList{}, err
	}
	note := strings.TrimSpace(req.Note)
	if !telegramUserID(req.User) || !telegramUserID(req.Author) || note == "" || utf8.RuneCountInString(note) > noteMaxRunes {
		return creatorv1.UserNoteList{}, fault(CodeInvalidArgument, "a user, an author and a note are required")
	}
	if err := s.AddUserNote(ctx, req.User, req.Author, note); err != nil {
		return creatorv1.UserNoteList{}, a.storeErr("add note", err)
	}
	return a.AdminUserNotes(ctx, creatorv1.UserNotesRequest{Caller: req.Caller, User: req.User})
}
