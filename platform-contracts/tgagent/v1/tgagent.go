// Package tgagentv1 is the contract of tgagent, the service that holds Telegram
// USER accounts (MTProto sessions) and lets projects and agents act through
// them.
//
// Two audiences, kept apart on purpose:
//
//   - svc.v1.tgagent.admin.* — the operator console. Only service id "panel"
//     may call it, and every request names the operator (Actor) the panel
//     decided on from its own session, so the daemon can audit who did it.
//   - svc.v1.tgagent.call — how projects and the agent use an account. A caller
//     is a service id; an account's policy lists which service ids may use it
//     (default: none), and writes additionally pass the account's write_allow.
//
// # Secrets
//
// The login subjects carry a phone number, a login code, a 2FA password and an
// api_hash. They travel only panel → tgagent, are never echoed in any reply,
// and the daemon never logs or audits them. NATS must use TLS in production
// for these subjects: until it does, anyone who can read the wire between the
// panel and the daemon can read them. Prefer QR login (LoginMethodQR), which
// carries no code or password at all.
//
// The session and the encryption key are never carried by any subject, and no
// subject exports them.
//
// Errors use errors/v1; the machine-readable Reason is one of the Reason*
// constants below, or — for a refused Telegram tool — the tool error code
// (invalid_input, policy_refused, flood_wait, recipient_cap, not_found,
// unsupported, telegram_error, timeout).
package tgagentv1

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Service is tgagent's identity in a subject.
const Service = "tgagent"

// AdminService is the only service id allowed on the admin subjects.
const AdminService = "panel"

// SubjQueue is the queue group, so several daemon replicas share the load.
// (Sessions are local to the replica that holds the account lock; run one
// replica per data directory.)
const SubjQueue = "tgagent-workers"

// Subjects, svc.v1.tgagent.<endpoint> (G-12).
//
// Metadata for every subject (PC-05) unless stated otherwise:
//
//	kind: command/query, request-reply · version: v1
//	producer: see each · consumer: tgagent
//	authorization: Caller HMAC (service id + service key) AND the service id
//	               rules stated per subject
//	correlation: none; flow_id ties a login's steps together
const (
	// SubjCall — command. Runs one tool on one account.
	// producer: tgagent-client role (MCP, projects) · timeout: 20s (the
	// daemon's handler budget; wait_for_message returns timed_out when it is
	// reached, so loop over it) · retry: reads safe; writes are NOT idempotent
	// (a retry after a timeout may send twice)
	// authorization: service id must be in the account policy's callers; writes
	// also pass write_allow and the recipient cap.
	SubjCall = "svc.v1.tgagent.call"

	// SubjAdminAccounts — query. All accounts. producer: panel · retry: safe
	SubjAdminAccounts = "svc.v1.tgagent.admin.accounts"
	// SubjAdminAccount — query. One account. producer: panel · retry: safe
	SubjAdminAccount = "svc.v1.tgagent.admin.account"
	// SubjAdminRemove — command. Logs out on Telegram and deletes the account.
	// Refused while a call is in flight or another process holds the account.
	// producer: panel · retry: safe (a repeat finds nothing: not_found)
	SubjAdminRemove = "svc.v1.tgagent.admin.account.remove"
	// SubjAdminPolicyGet — query. producer: panel · retry: safe
	SubjAdminPolicyGet = "svc.v1.tgagent.admin.policy.get"
	// SubjAdminPolicySet — command. Replaces the account's policy (keeps
	// send_file_dirs). producer: panel · retry: safe (replaces, idempotent)
	SubjAdminPolicySet = "svc.v1.tgagent.admin.policy.set"
	// SubjAdminAudit — query. Newest-first page of the audit log (metadata only,
	// never message text). producer: panel · retry: safe
	SubjAdminAudit = "svc.v1.tgagent.admin.audit"
	// SubjAdminTest — command. Connects the account and reads get_me.
	// producer: panel · timeout: 20s · retry: safe
	SubjAdminTest = "svc.v1.tgagent.admin.account.test"

	// SubjAdminLoginStart — command. Begins adding an account; carries api_hash
	// (secret). Replies with a flow_id. One login per account name at a time;
	// the flow expires on its own and leaves nothing behind when abandoned.
	// producer: panel · retry: NOT safe after a timeout (ask login.cancel)
	SubjAdminLoginStart = "svc.v1.tgagent.admin.login.start"
	// SubjAdminLoginPhone — command. Carries the phone number (secret).
	SubjAdminLoginPhone = "svc.v1.tgagent.admin.login.phone"
	// SubjAdminLoginCode — command. Carries the login code (secret).
	SubjAdminLoginCode = "svc.v1.tgagent.admin.login.code"
	// SubjAdminLoginPassword — command. Carries the 2FA password (secret).
	SubjAdminLoginPassword = "svc.v1.tgagent.admin.login.password"
	// SubjAdminLoginQR — command. Switches to QR login (if not yet) and returns
	// the token URL to render; call it repeatedly to poll until step == done.
	SubjAdminLoginQR = "svc.v1.tgagent.admin.login.qr"
	// SubjAdminLoginCancel — command. Abandons the flow and deletes its files.
	SubjAdminLoginCancel = "svc.v1.tgagent.admin.login.cancel"

	// Tags (additive, 2026-12-09; see tags.go). Same metadata as the admin
	// subjects above: producer panel, consumer tgagent, Caller HMAC + service
	// id "panel" + a non-zero Actor, which is written to the audit log.

	// SubjAdminTags — query. Every tag with its policy, groups, accounts and
	// the join status of each (group, account). producer: panel · retry: safe
	SubjAdminTags = "svc.v1.tgagent.admin.tags"
	// SubjAdminTagSave — command. Creates (ID empty) or replaces a tag: name,
	// policy and groups. Version is the tag version the operator last saw
	// (optimistic lock). producer: panel · retry: safe (a repeat after success
	// answers version_conflict, never a silent overwrite)
	SubjAdminTagSave = "svc.v1.tgagent.admin.tag.save"
	// SubjAdminTagDelete — command. Deletes a tag (the accounts stay; the
	// access that came from the tag goes at once) and cancels its queued joins.
	// producer: panel · retry: safe (a repeat finds nothing: tag_not_found)
	SubjAdminTagDelete = "svc.v1.tgagent.admin.tag.delete"
	// SubjAdminAccountTags — command. Adds and/or removes tags on several
	// accounts at once. All-or-nothing validation before any change.
	// producer: panel · retry: safe (idempotent)
	SubjAdminAccountTags = "svc.v1.tgagent.admin.account.tags"
	// SubjAdminJoinRetry — command. Puts failed group joins back in the queue.
	// producer: panel · retry: safe (idempotent)
	SubjAdminJoinRetry = "svc.v1.tgagent.admin.tag.join.retry"
)

// AdminSubjects lists every admin subject. The NATS roles are built from it:
// only the panel may publish these, only tgagent may subscribe.
func AdminSubjects() []string {
	return []string{
		SubjAdminAccounts, SubjAdminAccount, SubjAdminRemove, SubjAdminPolicyGet, SubjAdminPolicySet,
		SubjAdminAudit, SubjAdminTest,
		SubjAdminLoginStart, SubjAdminLoginPhone, SubjAdminLoginCode, SubjAdminLoginPassword,
		SubjAdminLoginQR, SubjAdminLoginCancel,
		SubjAdminTags, SubjAdminTagSave, SubjAdminTagDelete, SubjAdminAccountTags, SubjAdminJoinRetry,
	}
}

// AllSubjects is everything tgagent answers.
func AllSubjects() []string { return append(AdminSubjects(), SubjCall) }

// Reasons attached to a refusal in errors/v1 DetailReason.
const (
	// ReasonCallerNotAllowed — PermissionDenied. The service id is not in the
	// account's callers (also used for a bad service key).
	ReasonCallerNotAllowed = "caller_not_allowed"
	// ReasonNotAdmin — PermissionDenied. An admin subject was called by a
	// service other than "panel".
	ReasonNotAdmin = "not_admin"
	// ReasonActorRequired — InvalidArgument. An admin request without actor.
	ReasonActorRequired = "actor_required"
	// ReasonAccountNotFound — NotFound.
	ReasonAccountNotFound = "account_not_found"
	// ReasonNotLoggedIn — FailedPrecondition. The account has no valid session.
	ReasonNotLoggedIn = "not_logged_in"
	// ReasonAccountBusy — Conflict. Another process holds the account.
	ReasonAccountBusy = "account_busy"
	// ReasonInUse — Conflict. A call or a login is in flight; retry later.
	ReasonInUse = "in_use"
	// ReasonTelegramUnreachable — Unavailable. The connection to Telegram failed.
	ReasonTelegramUnreachable = "telegram_unreachable"
	// ReasonUnknownTool — InvalidArgument.
	ReasonUnknownTool = "unknown_tool"
	// ReasonInvalidInput — InvalidArgument (also a tool's invalid_input).
	ReasonInvalidInput = "invalid_input"
	// ReasonLogoutFailed — Unavailable. auth.logOut failed; retry, or remove
	// with LocalOnly.
	ReasonLogoutFailed = "logout_failed"
	// ReasonNoFlow — NotFound. The login flow expired or never existed.
	ReasonNoFlow = "no_flow"
	// ReasonWrongStep — Conflict. The flow is not at that step.
	ReasonWrongStep = "wrong_step"
	// ReasonFlowBusy — Conflict. A login for this account name is running.
	ReasonFlowBusy = "busy"
	// ReasonExists — Conflict. The account name is taken.
	ReasonExists = "exists"
	// ReasonTagNotFound — NotFound (or InvalidArgument when a request names a
	// tag that does not exist). See tags.go for the other tag reasons.
	ReasonTagNotFound = "tag_not_found"
)

// DetailRetryAfter is the errors/v1 Details key carrying seconds to wait.
const DetailRetryAfter = "retry_after_seconds"

// ── metadata ───────────────────────────────────────────────────────────────

// Caller identifies the calling service (same shape as the wallet's).
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// Validate checks the caller identified itself.
func (c Caller) Validate() error {
	switch {
	case c.ServiceID == "":
		return fmt.Errorf("tgagentv1: service_id is required")
	case strings.ContainsAny(c.ServiceID, " \t\n"):
		return fmt.Errorf("tgagentv1: service_id %q must not contain whitespace", c.ServiceID)
	case c.ServiceKey == "":
		return fmt.Errorf("tgagentv1: service_key is required")
	}
	return nil
}

var nameRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// ValidAccountName reports whether s is a legal account name.
func ValidAccountName(s string) bool { return nameRE.MatchString(s) }

// Admin is embedded in every admin request.
type Admin struct {
	Caller Caller `json:"caller"`
	// Actor is the operator's Telegram id, decided by the panel from its own
	// session. The daemon trusts it only because the caller proved to be the
	// panel; it is written to the audit log.
	Actor int64 `json:"actor"`
}

// Validate checks caller and actor.
func (a Admin) Validate() error {
	if err := a.Caller.Validate(); err != nil {
		return err
	}
	if a.Actor <= 0 {
		return fmt.Errorf("tgagentv1: actor is required")
	}
	return nil
}

func needName(n string) error {
	if !ValidAccountName(n) {
		return fmt.Errorf("tgagentv1: invalid account name %q", n)
	}
	return nil
}

// ── call ───────────────────────────────────────────────────────────────────

// CallRequest runs one tool. Tool and Args are exactly the tgagent tools
// (get_me, read_messages, send_message, click_button, …) with their JSON args.
type CallRequest struct {
	Caller  Caller          `json:"caller"`
	Account string          `json:"account"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// Validate checks the request.
func (r CallRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	// Only the emoji search may leave the choice of account to the daemon.
	if r.Account != "" || r.Caller.ServiceID != CallerEmojiSearch {
		if err := needName(r.Account); err != nil {
			return err
		}
	}
	if r.Tool == "" || len(r.Tool) > 64 {
		return fmt.Errorf("tgagentv1: tool is required")
	}
	if len(r.Args) > 1<<20 {
		return fmt.Errorf("tgagentv1: args too large")
	}
	return nil
}

// CallReply is the tool's result object; content from Telegram carries
// "untrusted": true inside it.
type CallReply struct {
	Result json.RawMessage `json:"result"`
}

// ── accounts ───────────────────────────────────────────────────────────────

// AccountSummary describes one account. Never contains the session, the key,
// the phone number or the api_hash.
type AccountSummary struct {
	Name            string   `json:"name"`
	Display         string   `json:"display,omitempty"`
	Username        string   `json:"username,omitempty"`
	LoggedIn        bool     `json:"logged_in"`
	Connected       bool     `json:"connected"`
	LoginInProgress bool     `json:"login_in_progress,omitempty"`
	LastUsed        *string  `json:"last_used,omitempty"`   // RFC3339
	FloodUntil      *string  `json:"flood_until,omitempty"` // RFC3339; set while a FLOOD_WAIT is active
	ProxySet        bool     `json:"proxy_set"`
	Callers         []string `json:"callers"`
	// Tags are the account's tags (id and name), only the ones that exist.
	// Additive (2026-12-09); absent from an old daemon.
	Tags []TagRef `json:"tags,omitempty"`
}

// AccountsRequest lists accounts.
type AccountsRequest struct {
	Admin
}

// Validate checks the request.
func (r AccountsRequest) Validate() error { return r.Admin.Validate() }

// AccountsReply is the list.
type AccountsReply struct {
	Accounts []AccountSummary `json:"accounts"`
}

// AccountRequest addresses one account (account, test, policy.get).
type AccountRequest struct {
	Admin
	Name string `json:"name"`
}

// Validate checks the request.
func (r AccountRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return needName(r.Name)
}

// AccountReply is one account.
type AccountReply struct {
	Account AccountSummary `json:"account"`
	// Proxy is the account proxy with credentials masked, "" if none.
	Proxy string `json:"proxy,omitempty"`
}

// RemoveRequest removes an account. Confirm must equal Name.
type RemoveRequest struct {
	Admin
	Name    string `json:"name"`
	Confirm string `json:"confirm"`
	// LocalOnly skips auth.logOut (the Telegram session then has to be closed
	// from Settings > Devices).
	LocalOnly bool `json:"local_only,omitempty"`
}

// Validate checks the request.
func (r RemoveRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if err := needName(r.Name); err != nil {
		return err
	}
	if r.Confirm != r.Name {
		return fmt.Errorf("tgagentv1: confirm must equal the account name")
	}
	return nil
}

// RemoveReply confirms the removal.
type RemoveReply struct {
	Removed bool `json:"removed"`
}

// TestReply is the result of admin.account.test.
type TestReply struct {
	OK         bool   `json:"ok"`
	UserID     int64  `json:"user_id,omitempty"`
	Username   string `json:"username,omitempty"`
	Name       string `json:"name,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// ── policy ─────────────────────────────────────────────────────────────────

// Policy is an account's policy. WriteAllow entries: "*", "bots", "me",
// "@username", a numeric id, "+invitehash". Callers are service ids.
type Policy struct {
	WriteAllow             []string `json:"write_allow"`
	Callers                []string `json:"callers"`
	MaxNewRecipientsPerDay int      `json:"max_new_recipients_per_day"`
	FloodWaitCapSeconds    int      `json:"flood_wait_cap_seconds"`
}

// PolicyGetReply is the current policy. Policy is always the account's OWN
// policy (what policy.set replaces), never the effective one, so an editor
// that saves it back cannot copy tag access into the account.
type PolicyGetReply struct {
	Policy    Policy `json:"policy"`
	IsDefault bool   `json:"is_default"`
	// Effective is the policy in force: the account's own plus all of its
	// tags (additive, 2026-12-09; absent from an old daemon or when the
	// account has no tags). Sources says where each part comes from.
	Effective *Policy        `json:"effective,omitempty"`
	Sources   *PolicySources `json:"sources,omitempty"`
	Tags      []TagRef       `json:"tags,omitempty"`
}

// PolicySetRequest replaces the policy.
type PolicySetRequest struct {
	Admin
	Name   string `json:"name"`
	Policy Policy `json:"policy"`
}

// Validate checks the request shape (entries are validated by the daemon).
func (r PolicySetRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return needName(r.Name)
}

// ── audit ──────────────────────────────────────────────────────────────────

// AuditRequest pages the audit log, newest first.
type AuditRequest struct {
	Admin
	Name   string `json:"name"`
	Limit  int    `json:"limit,omitempty"`  // default 100, max 200
	Offset int    `json:"offset,omitempty"` // entries to skip
}

// Validate checks the request.
func (r AuditRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.Limit < 0 || r.Offset < 0 {
		return fmt.Errorf("tgagentv1: negative paging")
	}
	return needName(r.Name)
}

// AuditEntry is one line: metadata only, never message text.
type AuditEntry struct {
	Time       string `json:"time"`
	Tool       string `json:"tool"`
	Peer       string `json:"peer,omitempty"`
	MessageID  int    `json:"message_id,omitempty"`
	Caller     string `json:"caller,omitempty"`
	Actor      int64  `json:"actor,omitempty"`
	Outcome    string `json:"outcome"`
	DurationMS int64  `json:"duration_ms"`
}

// AuditReply is a page; NextOffset is 0 when there is no more.
type AuditReply struct {
	Entries    []AuditEntry `json:"entries"`
	NextOffset int          `json:"next_offset,omitempty"`
}

// ── login ──────────────────────────────────────────────────────────────────

// Login methods.
const (
	LoginMethodPhone = "phone"
	LoginMethodQR    = "qr"
)

// Login steps.
const (
	StepPhone    = "phone"
	StepCode     = "code"
	StepPassword = "password"
	StepQR       = "qr"
	StepDone     = "done"
	// StepCancelled is the reply to login.cancel.
	StepCancelled = "cancelled"
)

// LoginStartRequest begins adding an account. APIHash is a secret.
type LoginStartRequest struct {
	Admin
	Name    string `json:"name"`
	APIID   int    `json:"api_id"`
	APIHash string `json:"api_hash"`
	Proxy   string `json:"proxy,omitempty"` // socks5://[user:pass@]host:port
	Method  string `json:"method"`
	// Tags are tag ids the new account gets when the login completes
	// (additive, 2026-12-09). Unknown ids are refused at start.
	Tags []string `json:"tags,omitempty"`
}

// Validate checks the request.
func (r LoginStartRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if err := needName(r.Name); err != nil {
		return err
	}
	if r.APIID <= 0 || r.APIHash == "" {
		return fmt.Errorf("tgagentv1: api_id and api_hash are required")
	}
	if r.Method != LoginMethodPhone && r.Method != LoginMethodQR {
		return fmt.Errorf("tgagentv1: method must be phone or qr")
	}
	return validTagIDs("tags", r.Tags)
}

// LoginStepRequest is a later step of a flow. Exactly the field for the step
// is used: Phone, Code or Password (all secrets); QR and Cancel use none.
type LoginStepRequest struct {
	Admin
	FlowID   string `json:"flow_id"`
	Phone    string `json:"phone,omitempty"`
	Code     string `json:"code,omitempty"`
	Password string `json:"password,omitempty"`
}

// Validate checks the request.
func (r LoginStepRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.FlowID == "" || len(r.FlowID) > 64 {
		return fmt.Errorf("tgagentv1: flow_id is required")
	}
	return nil
}

// StepError is a recoverable problem with the last step; the flow stays at its
// step (or moves back) so the panel can show Message and let the operator
// retry. Fatal means the flow was torn down. Message is Persian and safe to
// show.
type StepError struct {
	Reason            string `json:"reason"` // e.g. code_invalid, code_expired, flood_wait, phone_flood, password_invalid
	Message           string `json:"message"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
	Fatal             bool   `json:"fatal,omitempty"`
}

// LoginReply is the state of a flow. It never contains a phone, code,
// password, api_hash or session.
type LoginReply struct {
	FlowID  string     `json:"flow_id"`
	Name    string     `json:"name"`
	Step    string     `json:"step"`
	QRURL   string     `json:"qr_url,omitempty"` // tg://login?token=…, render as a QR
	Display string     `json:"display,omitempty"`
	Error   *StepError `json:"error,omitempty"`
}
