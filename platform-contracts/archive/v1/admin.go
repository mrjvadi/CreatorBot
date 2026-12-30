package archivev1

import (
	"fmt"
	"strings"
)

// Admin subjects: the operator console. Only the panel publishes them, only
// mediaarchive answers. Every request names the operator (Actor) the panel
// decided on from its own session, and mediaarchive audits what they did.
//
// All: producer panel · consumer mediaarchive · timeout 5s.
const (
	// SubjAdminSources — query. retry: safe
	SubjAdminSources = "svc.v1.archive.admin.sources"
	// SubjAdminSourceSave — command. Creates (ID 0) or updates a source.
	// retry: safe (updates replace; a repeated create answers handle_exists)
	SubjAdminSourceSave = "svc.v1.archive.admin.source.save"
	// SubjAdminSourceState — command. Pauses or resumes. retry: safe
	SubjAdminSourceState = "svc.v1.archive.admin.source.state"
	// SubjAdminBackfill — command. Sets how far back the older-posts walk goes.
	// retry: safe
	SubjAdminBackfill = "svc.v1.archive.admin.source.backfill"
	// SubjAdminItems — query. Pipeline items with filters. retry: safe
	SubjAdminItems = "svc.v1.archive.admin.items"
	// SubjAdminItemRetry — command. Puts one failed item back in the queue.
	// retry: safe
	SubjAdminItemRetry = "svc.v1.archive.admin.item.retry"
	// SubjAdminItemsReprocess — command. Puts the posts skipped as
	// "no_file_or_bot_link" back in the queue to be read and classified again.
	// retry: safe
	SubjAdminItemsReprocess = "svc.v1.archive.admin.items.reprocess"
	// SubjAdminReviews — query. The review queue. retry: safe
	SubjAdminReviews = "svc.v1.archive.admin.reviews"
	// SubjAdminReviewFix — command. Replaces an item's metadata. retry: safe
	SubjAdminReviewFix = "svc.v1.archive.admin.review.fix"
	// SubjAdminReviewApprove — command. Publishes a reviewed item. retry: safe
	SubjAdminReviewApprove = "svc.v1.archive.admin.review.approve"
	// SubjAdminReviewReject — command. Drops a reviewed item. retry: safe
	SubjAdminReviewReject = "svc.v1.archive.admin.review.reject"
	// SubjAdminAssets — query. Catalog search. retry: safe
	SubjAdminAssets = "svc.v1.archive.admin.assets"
	// SubjAdminWithdraw — command. Withdraws an asset from the catalog.
	// retry: safe
	SubjAdminWithdraw = "svc.v1.archive.admin.withdraw"
	// SubjAdminReviewGroups — query. The review queue, one entry per title.
	// retry: safe
	SubjAdminReviewGroups = "svc.v1.archive.admin.review.groups"
	// SubjAdminGroupFix — command. Replaces the title, kind or year of every
	// item of a review group at once; a title that equals another group's
	// merges the two. retry: safe
	SubjAdminGroupFix = "svc.v1.archive.admin.review.group.fix"
	// SubjAdminGroupApprove — command. Publishes the chosen items of a review
	// group (or all of them). retry: safe (an item already decided is skipped)
	SubjAdminGroupApprove = "svc.v1.archive.admin.review.group.approve"
	// SubjAdminGroupReject — command. Drops the chosen items of a review
	// group (or all of them). retry: safe
	SubjAdminGroupReject = "svc.v1.archive.admin.review.group.reject"
	// SubjAdminAssetGroups — query. The catalog, one entry per title.
	// retry: safe
	SubjAdminAssetGroups = "svc.v1.archive.admin.asset.groups"
	// SubjAdminStats — query. Counts by state, live progress. retry: safe
	SubjAdminStats = "svc.v1.archive.admin.stats"
)

// AdminSubjects lists every admin subject. The NATS roles are built from it.
func AdminSubjects() []string {
	return []string{
		SubjAdminSources, SubjAdminSourceSave, SubjAdminSourceState, SubjAdminBackfill,
		SubjAdminItems, SubjAdminItemRetry, SubjAdminItemsReprocess, SubjAdminReviews, SubjAdminReviewFix,
		SubjAdminReviewApprove, SubjAdminReviewReject, SubjAdminAssets, SubjAdminWithdraw,
		SubjAdminStats, SubjAdminReviewGroups, SubjAdminGroupFix, SubjAdminGroupApprove,
		SubjAdminGroupReject, SubjAdminAssetGroups,
	}
}

// AllSubjects is everything mediaarchive answers.
func AllSubjects() []string { return append(AdminSubjects(), SubjCatalog) }

// Source states.
const (
	// SourceRunning — the source is being read.
	SourceRunning = "running"
	// SourcePaused — by the operator or after repeated failures (see LastError).
	SourcePaused = "paused"
)

// Pipeline item states.
const (
	// ItemQueued — seen, not yet worked on.
	ItemQueued = "queued"
	// ItemFetching — the file is being obtained (bot flow in progress).
	ItemFetching = "fetching"
	// ItemReview — metadata is uncertain; waits for an operator.
	ItemReview = "review"
	// ItemReady — metadata settled, waiting to be forwarded.
	ItemReady = "ready"
	// ItemPublished — forwarded; in the catalog.
	ItemPublished = "published"
	// ItemSkipped — nothing to archive in this post (see Reason).
	ItemSkipped = "skipped"
	// ItemProtected — the source forbids forwarding; never bypassed.
	ItemProtected = "protected"
	// ItemDuplicate — the same file or episode is already archived.
	ItemDuplicate = "duplicate"
	// ItemFailed — gave up after retries (see Reason).
	ItemFailed = "failed"
	// ItemUncertain — a write may or may not have happened; never repeated
	// automatically, an operator decides.
	ItemUncertain = "uncertain"
	// ItemRejected — an operator dropped it.
	ItemRejected = "rejected"
)

// Admin is embedded in every admin request.
type Admin struct {
	// Actor is the operator's Telegram id, from the panel's own session.
	Actor int64 `json:"actor"`
}

// Validate checks the actor.
func (a Admin) Validate() error {
	if a.Actor <= 0 {
		return fmt.Errorf("archivev1: actor is required")
	}
	return nil
}

// Source is one channel being archived.
type Source struct {
	ID int64 `json:"id"`
	// Handle is the channel, "@Hollywood_Ar".
	Handle string `json:"handle"`
	// Account is the tgagent account that reads it.
	Account string `json:"account"`
	State   string `json:"state"`
	// RatePerMin is how many posts are handled per minute.
	RatePerMin int `json:"rate_per_min"`
	// Cursor is the newest source message id handled; BackfillCursor is the
	// oldest handled while walking back, 0 before the walk starts.
	Cursor         int64 `json:"cursor"`
	BackfillCursor int64 `json:"backfill_cursor"`
	// BackfillActive is true while the walk back is still running.
	BackfillActive bool `json:"backfill_active"`
	// BackfillUntilID stops the walk at that message id (0 = to the start).
	BackfillUntilID int64 `json:"backfill_until_id,omitempty"`
	// LastError is the last thing that stopped progress, never a secret.
	LastError string `json:"last_error,omitempty"`
}

// SourcesRequest lists sources.
type SourcesRequest struct{ Admin }

// Validate checks the request.
func (r SourcesRequest) Validate() error { return r.Admin.Validate() }

// SourcesReply is the list.
type SourcesReply struct {
	Sources []Source `json:"sources"`
}

// SourceSaveRequest creates (ID 0) or updates a source.
type SourceSaveRequest struct {
	Admin
	ID         int64  `json:"id"`
	Handle     string `json:"handle"`
	Account    string `json:"account"`
	RatePerMin int    `json:"rate_per_min"`
}

// Validate checks the request.
func (r SourceSaveRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.Handle, "@") || len(r.Handle) < 3 || strings.ContainsAny(r.Handle, " \t\n/"):
		return fmt.Errorf("archivev1: handle must look like @channel")
	case strings.TrimSpace(r.Account) == "":
		return fmt.Errorf("archivev1: account is required")
	case r.RatePerMin < 1 || r.RatePerMin > 60:
		return fmt.Errorf("archivev1: rate must be 1..60 posts a minute")
	case r.ID < 0:
		return fmt.Errorf("archivev1: negative id")
	}
	return nil
}

// SourceReply is the source after a change.
type SourceReply struct {
	Source Source `json:"source"`
}

// SourceStateRequest pauses or resumes a source.
type SourceStateRequest struct {
	Admin
	ID    int64  `json:"id"`
	State string `json:"state"`
}

// Validate checks the request.
func (r SourceStateRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.ID <= 0 || (r.State != SourceRunning && r.State != SourcePaused) {
		return fmt.Errorf("archivev1: id and a running|paused state are required")
	}
	return nil
}

// BackfillRequest sets where the older-posts walk stops. UntilID 0 means to
// the very first post; Off stops the walk.
type BackfillRequest struct {
	Admin
	ID      int64 `json:"id"`
	UntilID int64 `json:"until_id"`
	Off     bool  `json:"off,omitempty"`
}

// Validate checks the request.
func (r BackfillRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.ID <= 0 || r.UntilID < 0 {
		return fmt.Errorf("archivev1: id is required and until_id cannot be negative")
	}
	return nil
}
