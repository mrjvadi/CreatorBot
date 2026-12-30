package tgagentv1

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tags: a named bundle of policy and groups that many accounts share
// (additive, 2026-12-09; design in tgagent/TAGS.md).
//
// The effective policy of an account is its own policy plus its tags
// (write_allow and callers: union; the two numeric limits: the account's own
// value, else the strictest non-zero tag value, else the default). send_file_dirs
// belongs to the account only. The tag is read live at every use, so a change
// or a removal applies at once.
//
// A tag also lists groups. An account that carries the tag is joined to each
// group automatically, one join per minute for the whole daemon, through a
// temporary invite link made by the tag group's inviter account (an account
// that is admin of the group). The link never leaves the daemon.

// Limits.
const (
	MaxTagsPerAccount = 16
	MaxTagNameRunes   = 32
	MaxTagGroups      = 20
	MaxBulkAccounts   = 100
	MaxGroupTitle     = 128
)

// Tag-specific reasons (errors/v1 DetailReason).
const (
	// ReasonTagNameTaken — Conflict. Another tag has this name (case-insensitive).
	ReasonTagNameTaken = "tag_name_taken"
	// ReasonVersionConflict — Conflict. The tag changed since the operator read
	// it; Details["version"] carries the current version. Reload and retry.
	ReasonVersionConflict = "version_conflict"
	// ReasonTooManyTags — FailedPrecondition. An account would exceed MaxTagsPerAccount.
	ReasonTooManyTags = "too_many_tags"
	// ReasonInviterNotFound — InvalidArgument. A group's inviter is not an account.
	ReasonInviterNotFound = "inviter_not_found"
	// ReasonTagsUnreadable — FailedPrecondition. tags.json on the daemon cannot
	// be read; tags grant nothing until an operator fixes the file. Saving is
	// refused so the unreadable file is never overwritten.
	ReasonTagsUnreadable = "tags_unreadable"
)

// DetailVersion is the errors/v1 Details key carrying a tag's current version.
const DetailVersion = "version"

// Join statuses of one (group, account).
const (
	JoinStatusJoined = "joined"
	JoinStatusQueued = "queued"
	JoinStatusFailed = "failed"
	// JoinStatusInviter marks the group's inviter account: it is in by definition.
	JoinStatusInviter = "inviter"
)

// Join reasons (stable machine strings; the panel translates them). A queued
// join may carry one too (the last attempt's reason, or flood_wait).
const (
	JoinReasonInviterMissing     = "inviter_missing"       // the inviter account was removed
	JoinReasonInviterNotLoggedIn = "inviter_not_logged_in" // the inviter has no session
	JoinReasonInviterUnreachable = "inviter_unreachable"   // could not connect as the inviter
	JoinReasonInviterNotAdmin    = "inviter_not_admin"     // the inviter is not admin of the group
	JoinReasonInviterNoInvite    = "inviter_no_invite_right"
	JoinReasonChatNotFound       = "chat_not_found" // the inviter does not know the chat
	JoinReasonInviteFailed       = "invite_failed"  // Telegram refused to create the link
	JoinReasonInviteExpired      = "invite_expired" // the link was not valid when used
	JoinReasonNotLoggedIn        = "account_not_logged_in"
	JoinReasonUnreachable        = "account_unreachable"
	JoinReasonJoinFailed         = "join_failed"
	JoinReasonFloodWait          = "flood_wait"
	JoinReasonBanned             = "banned"         // the account is banned from the group
	JoinReasonTooManyChats       = "too_many_chats" // the account is in too many chats
	JoinReasonGroupFull          = "group_full"
	JoinReasonApprovalRequired   = "approval_required" // the group demands admin approval
	JoinReasonInternal           = "internal"
)

// SourceOwn is the source name for what the account's own policy contributes.
const SourceOwn = "own"

var tagIDRE = regexp.MustCompile(`^t_[0-9a-f]{12}$`)

// ValidTagID reports whether s has the shape of a tag id.
func ValidTagID(s string) bool { return tagIDRE.MatchString(s) }

func validTagIDs(field string, ids []string) error {
	if len(ids) > MaxTagsPerAccount {
		return fmt.Errorf("tgagentv1: too many %s", field)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !ValidTagID(id) {
			return fmt.Errorf("tgagentv1: invalid tag id in %s", field)
		}
		if seen[id] {
			return fmt.Errorf("tgagentv1: duplicate tag id in %s", field)
		}
		seen[id] = true
	}
	return nil
}

// ValidTagName reports whether s is a legal tag name: 1..32 characters after
// trimming, no control characters.
func ValidTagName(s string) bool {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < 1 || n > MaxTagNameRunes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// TagRef is a tag's id and current name.
type TagRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PolicySources says where the effective policy comes from. Every list holds
// SourceOwn and/or tag ids, in that order of appearance.
type PolicySources struct {
	// WriteAllow maps each effective entry to its sources. Group chat ids a
	// tag joins appear here too, sourced from that tag.
	WriteAllow map[string][]string `json:"write_allow"`
	Callers    map[string][]string `json:"callers"`
	// MaxNewRecipientsPerDay / FloodWaitCapSeconds list who set the value in
	// force: ["own"], the tag(s) with the strictest value, or empty (default).
	MaxNewRecipientsPerDay []string `json:"max_new_recipients_per_day"`
	FloodWaitCapSeconds    []string `json:"flood_wait_cap_seconds"`
}

// TagGroup is a group or channel a tag keeps its accounts in. ChatID is the
// Bot-API style id (negative: -100… for channels and supergroups). Inviter is
// the name of an account of ours that is admin of the chat with the right to
// invite; it makes the temporary links.
type TagGroup struct {
	ChatID  int64  `json:"chat_id"`
	Title   string `json:"title,omitempty"` // the operator's label; the daemon fills it once it learns the real one
	Inviter string `json:"inviter"`
}

// JoinState is the join status of one account in one group.
type JoinState struct {
	Account  string `json:"account"`
	Status   string `json:"status"` // JoinStatus*
	Reason   string `json:"reason,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
	// NextAttemptAt (RFC3339) is set while queued and a time is known.
	NextAttemptAt *string `json:"next_attempt_at,omitempty"`
	UpdatedAt     *string `json:"updated_at,omitempty"`
}

// TagGroupInfo is a TagGroup with the status of every account of the tag.
type TagGroupInfo struct {
	TagGroup
	Members []JoinState `json:"members"`
}

// TagInfo is one tag as the panel shows it.
type TagInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"` // send it back unchanged in tag.save / tag.delete
	// Policy is what the tag adds (write_allow, callers) or limits (the two
	// numbers; 0 = not set by this tag).
	Policy    Policy         `json:"policy"`
	Groups    []TagGroupInfo `json:"groups"`
	Accounts  []string       `json:"accounts"` // account names that carry the tag
	CreatedAt string         `json:"created_at,omitempty"`
	UpdatedAt string         `json:"updated_at,omitempty"`
}

// TagsRequest lists the tags.
type TagsRequest struct {
	Admin
}

// Validate checks the request.
func (r TagsRequest) Validate() error { return r.Admin.Validate() }

// TagsReply is the list, ordered by name.
type TagsReply struct {
	Tags []TagInfo `json:"tags"`
}

// TagReply is one tag.
type TagReply struct {
	Tag TagInfo `json:"tag"`
}

// TagSaveRequest creates (ID empty, Version 0) or replaces a tag. Groups and
// Policy replace the stored ones as a whole.
type TagSaveRequest struct {
	Admin
	ID      string     `json:"id,omitempty"`
	Version int        `json:"version"`
	Name    string     `json:"name"`
	Policy  Policy     `json:"policy"`
	Groups  []TagGroup `json:"groups"`
}

// Validate checks the request shape (the daemon validates policy entries).
func (r TagSaveRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.ID != "" && !ValidTagID(r.ID) {
		return fmt.Errorf("tgagentv1: invalid tag id")
	}
	if r.Version < 0 {
		return fmt.Errorf("tgagentv1: negative version")
	}
	if r.ID != "" && r.Version == 0 {
		return fmt.Errorf("tgagentv1: version is required to change a tag")
	}
	if !ValidTagName(r.Name) {
		return fmt.Errorf("tgagentv1: invalid tag name")
	}
	if len(r.Policy.WriteAllow) > 200 || len(r.Policy.Callers) > 50 {
		return fmt.Errorf("tgagentv1: too many policy entries")
	}
	if r.Policy.MaxNewRecipientsPerDay < 0 || r.Policy.MaxNewRecipientsPerDay > 1000 ||
		r.Policy.FloodWaitCapSeconds < 0 || r.Policy.FloodWaitCapSeconds > 600 {
		return fmt.Errorf("tgagentv1: policy limit out of range")
	}
	if len(r.Groups) > MaxTagGroups {
		return fmt.Errorf("tgagentv1: too many groups")
	}
	seen := map[int64]bool{}
	for _, g := range r.Groups {
		if g.ChatID >= 0 {
			return fmt.Errorf("tgagentv1: chat_id must be negative (Bot-API style)")
		}
		if seen[g.ChatID] {
			return fmt.Errorf("tgagentv1: duplicate group")
		}
		seen[g.ChatID] = true
		if !ValidAccountName(g.Inviter) {
			return fmt.Errorf("tgagentv1: invalid inviter account name")
		}
		if utf8.RuneCountInString(g.Title) > MaxGroupTitle {
			return fmt.Errorf("tgagentv1: group title too long")
		}
	}
	return nil
}

// TagDeleteRequest deletes a tag. Version is the one the operator saw.
type TagDeleteRequest struct {
	Admin
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// Validate checks the request.
func (r TagDeleteRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if !ValidTagID(r.ID) {
		return fmt.Errorf("tgagentv1: invalid tag id")
	}
	if r.Version <= 0 {
		return fmt.Errorf("tgagentv1: version is required")
	}
	return nil
}

// TagDeleteReply says how many accounts lost the tag.
type TagDeleteReply struct {
	Deleted  bool `json:"deleted"`
	Accounts int  `json:"accounts"`
}

// AccountTagsRequest changes tags on several accounts. Every account and tag
// is checked first; if anything is wrong nothing changes. Adding a tag an
// account has, or removing one it lacks, is not an error.
type AccountTagsRequest struct {
	Admin
	Accounts []string `json:"accounts"`
	Add      []string `json:"add,omitempty"`
	Remove   []string `json:"remove,omitempty"`
}

// Validate checks the request.
func (r AccountTagsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if len(r.Accounts) == 0 || len(r.Accounts) > MaxBulkAccounts {
		return fmt.Errorf("tgagentv1: accounts must hold 1..%d names", MaxBulkAccounts)
	}
	seen := map[string]bool{}
	for _, n := range r.Accounts {
		if err := needName(n); err != nil {
			return err
		}
		if seen[n] {
			return fmt.Errorf("tgagentv1: duplicate account")
		}
		seen[n] = true
	}
	if len(r.Add) == 0 && len(r.Remove) == 0 {
		return fmt.Errorf("tgagentv1: nothing to add or remove")
	}
	if err := validTagIDs("add", r.Add); err != nil {
		return err
	}
	if err := validTagIDs("remove", r.Remove); err != nil {
		return err
	}
	for _, a := range r.Add {
		for _, d := range r.Remove {
			if a == d {
				return fmt.Errorf("tgagentv1: a tag cannot be both added and removed")
			}
		}
	}
	return nil
}

// AccountTagsReply is the changed accounts as they are now.
type AccountTagsReply struct {
	Accounts []AccountSummary `json:"accounts"`
}

// JoinRetryRequest re-queues failed joins of a tag. ChatID 0 means every
// group of the tag; Account "" means every account.
type JoinRetryRequest struct {
	Admin
	TagID   string `json:"tag_id"`
	ChatID  int64  `json:"chat_id,omitempty"`
	Account string `json:"account,omitempty"`
}

// Validate checks the request.
func (r JoinRetryRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if !ValidTagID(r.TagID) {
		return fmt.Errorf("tgagentv1: invalid tag id")
	}
	if r.Account != "" {
		return needName(r.Account)
	}
	return nil
}

// JoinRetryReply says how many joins went back in the queue.
type JoinRetryReply struct {
	Requeued int `json:"requeued"`
}
