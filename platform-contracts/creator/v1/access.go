package creatorv1

import (
	"encoding/json"
	"slices"
	"time"
)

// The panel's own admins, their permissions and the audit log. Creator keeps
// them; the panel enforces them. Audit rows and notes are only ever added.

const (
	SubjAdminPanelAccess    = "svc.v1.creator.admin.panel.access"
	SubjAdminPanelAdmins    = "svc.v1.creator.admin.panel.admins"
	SubjAdminPanelAdminSet  = "svc.v1.creator.admin.panel.admins.set"
	SubjAdminPanelAudit     = "svc.v1.creator.admin.panel.audit"
	SubjAdminPanelAuditAdd  = "svc.v1.creator.admin.panel.audit.add"
	SubjAdminPanelNotes     = "svc.v1.creator.admin.panel.notes"
	SubjAdminPanelNoteAdd   = "svc.v1.creator.admin.panel.notes.add"
	PanelAuditAdminsSet     = "access.set"
	PanelAuditNoteAdd       = "user.note"
	PanelAuditRefundRequest = "refund.requested"
	PanelAuditRefundResult  = "refund.result"
)

// The permissions a panel admin added from the page can hold. A new admin
// holds none. Money decisions and refunds are not among them: they belong to
// the owners named in the panel's own configuration.
const (
	PermView        = "view"
	PermUsers       = "users"
	PermBots        = "bots"
	PermAds         = "ads"
	PermFinanceView = "finance_view"
	PermVersions    = "versions"
	PermServers     = "servers"
	PermMonitoring  = "monitoring"
	PermAdmins      = "admins"
)

// PanelPermissions lists every grantable permission.
func PanelPermissions() []string {
	return []string{PermView, PermUsers, PermBots, PermAds, PermFinanceView, PermVersions, PermServers, PermMonitoring, PermAdmins}
}

// ValidPanelPermissions reports whether every entry is grantable.
func ValidPanelPermissions(perms []string) bool {
	all := PanelPermissions()
	return !slices.ContainsFunc(perms, func(p string) bool { return !slices.Contains(all, p) })
}

type PanelAccessRequest struct {
	Caller
	User string `json:"user"`
}

// PanelAccess is what one person holds now; empty when they are no admin.
type PanelAccess struct {
	Permissions []string `json:"permissions"`
}

type PanelAdmin struct {
	User        string    `json:"user"`
	Permissions []string  `json:"permissions"`
	AddedBy     string    `json:"added_by"`
	AddedAt     time.Time `json:"added_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type PanelAdminsRequest struct{ Caller }

type PanelAdminList struct {
	Items []PanelAdmin `json:"items"`
}

// PanelAdminSetRequest adds, changes or (Remove) removes a panel admin. An
// actor who is not an owner may only move permissions they hold themselves,
// and never their own.
type PanelAdminSetRequest struct {
	Caller
	User        string   `json:"user"`
	Permissions []string `json:"permissions"`
	Remove      bool     `json:"remove,omitempty"`
	Actor       string   `json:"actor"`
	ActorOwner  bool     `json:"actor_owner,omitempty"`
}

// PanelAuditEntry is one line of the append-only log.
type PanelAuditEntry struct {
	ID     int64           `json:"id,omitempty"`
	At     time.Time       `json:"at"`
	Actor  string          `json:"actor"`
	Action string          `json:"action"`
	Target string          `json:"target,omitempty"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

type PanelAuditAddRequest struct {
	Caller
	Entry PanelAuditEntry `json:"entry"`
}

// PanelAuditRequest filters the log, newest first. Before is the cursor.
type PanelAuditRequest struct {
	Caller
	Actor  string    `json:"actor,omitempty"`
	Action string    `json:"action,omitempty"`
	From   time.Time `json:"from,omitzero"`
	To     time.Time `json:"to,omitzero"`
	Before int64     `json:"before,omitempty"`
	Limit  int       `json:"limit,omitempty"`
}

type PanelAuditPage struct {
	Items      []PanelAuditEntry `json:"items"`
	NextBefore int64             `json:"next_before,omitempty"`
	Actions    []string          `json:"actions"`
}

// UserNote is an operator's internal note on a user; the user never sees it.
type UserNote struct {
	ID     int64     `json:"id"`
	User   string    `json:"user"`
	Author string    `json:"author"`
	Note   string    `json:"note"`
	At     time.Time `json:"at"`
}

type UserNotesRequest struct {
	Caller
	User string `json:"user"`
}

type UserNoteAddRequest struct {
	Caller
	User   string `json:"user"`
	Author string `json:"author"`
	Note   string `json:"note"`
}

type UserNoteList struct {
	Items []UserNote `json:"items"`
}
