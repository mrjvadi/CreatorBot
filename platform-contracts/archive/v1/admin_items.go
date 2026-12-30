package archivev1

import (
	"fmt"
	"strings"
)

// Metadata is what the parser found (or an operator set) about one file.
type Metadata struct {
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Year    int    `json:"year,omitempty"`
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
	Quality string `json:"quality,omitempty"`
	// Variant is VariantSub, VariantDub or empty; the pipeline sets it from
	// the source post, an operator fix leaves it as it is.
	Variant string `json:"variant,omitempty"`
}

// Validate checks the metadata is publishable.
func (m Metadata) Validate() error {
	switch {
	case m.Kind != KindFilm && m.Kind != KindSeries:
		return fmt.Errorf("archivev1: kind must be film or series")
	case strings.TrimSpace(m.Title) == "" || len(m.Title) > 300:
		return fmt.Errorf("archivev1: title is required (at most 300 bytes)")
	case m.Year < 0 || m.Year > 2100 || m.Season < 0 || m.Episode < 0:
		return fmt.Errorf("archivev1: year, season and episode must be sensible")
	}
	return nil
}

// PipelineItem is one source post on its way to the catalog.
type PipelineItem struct {
	ID       int64  `json:"id"`
	SourceID int64  `json:"source_id"`
	PostID   int64  `json:"post_id"`
	State    string `json:"state"`
	// Step is the last step reached: read, classify, fetch, metadata, publish.
	Step string `json:"step"`
	// Reason says why it is skipped, failed, in review or uncertain.
	Reason     string   `json:"reason,omitempty"`
	Attempts   int      `json:"attempts"`
	Confidence int      `json:"confidence"`
	Meta       Metadata `json:"meta"`
	// Transcript is the short, secret-free record of a bot flow.
	Transcript string `json:"transcript,omitempty"`
	Asset      string `json:"asset,omitempty"`
}

// ReprocessRequest re-reads the posts of a source that were skipped as having
// no file or bot link and classifies them again. Only skipped posts are
// touched; nothing that was ever forwarded is repeated.
type ReprocessRequest struct {
	Admin
	// SourceID limits it to one source (0 = every source).
	SourceID int64 `json:"source_id,omitempty"`
}

// Validate checks the request.
func (r ReprocessRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.SourceID < 0 {
		return fmt.Errorf("archivev1: source_id cannot be negative")
	}
	return nil
}

// ReprocessReply says how many posts were put back in the queue.
type ReprocessReply struct {
	Queued int `json:"queued"`
}

// Paging is embedded in list requests.
type Paging struct {
	Limit  int `json:"limit,omitempty"`  // default 50, max 200
	Offset int `json:"offset,omitempty"` // items to skip
}

func (p Paging) validate() error {
	if p.Limit < 0 || p.Limit > MaxPage || p.Offset < 0 {
		return fmt.Errorf("archivev1: paging out of range")
	}
	return nil
}

// ItemsRequest lists pipeline items; empty filters match everything.
type ItemsRequest struct {
	Admin
	Paging
	SourceID int64  `json:"source_id,omitempty"`
	State    string `json:"state,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Validate checks the request.
func (r ItemsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Paging.validate()
}

// ItemsReply is a page.
type ItemsReply struct {
	Items []PipelineItem `json:"items"`
	Total int            `json:"total"`
}

// ItemRequest addresses one pipeline item (retry, approve, reject).
type ItemRequest struct {
	Admin
	ItemID int64 `json:"item_id"`
}

// Validate checks the request.
func (r ItemRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.ItemID <= 0 {
		return fmt.Errorf("archivev1: item_id is required")
	}
	return nil
}

// ItemReply is the item after a change.
type ItemReply struct {
	Item PipelineItem `json:"item"`
}

// ReviewsRequest lists the review queue.
type ReviewsRequest struct {
	Admin
	Paging
}

// Validate checks the request.
func (r ReviewsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Paging.validate()
}

// ReviewFixRequest replaces an item's metadata (it stays in review until
// approved).
type ReviewFixRequest struct {
	Admin
	ItemID int64    `json:"item_id"`
	Meta   Metadata `json:"meta"`
}

// Validate checks the request.
func (r ReviewFixRequest) Validate() error {
	if err := (ItemRequest{Admin: r.Admin, ItemID: r.ItemID}).Validate(); err != nil {
		return err
	}
	return r.Meta.Validate()
}

// AssetsRequest searches the catalog.
type AssetsRequest struct {
	Admin
	Paging
	Query string `json:"query,omitempty"`
	State string `json:"state,omitempty"`
}

// Validate checks the request.
func (r AssetsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Paging.validate()
}

// AssetsReply is a page of catalog items.
type AssetsReply struct {
	Items []Item `json:"items"`
	Total int    `json:"total"`
}

// WithdrawRequest withdraws an asset: products hide it on their next sync.
type WithdrawRequest struct {
	Admin
	Asset  string `json:"asset"`
	Reason string `json:"reason,omitempty"`
}

// Validate checks the request.
func (r WithdrawRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.Asset) == "" {
		return fmt.Errorf("archivev1: asset is required")
	}
	return nil
}

// WithdrawReply says whether anything changed (a repeat changes nothing).
type WithdrawReply struct {
	Changed bool `json:"changed"`
}

// StatsRequest asks for the numbers.
type StatsRequest struct{ Admin }

// Validate checks the request.
func (r StatsRequest) Validate() error { return r.Admin.Validate() }

// StatsReply is the live picture.
type StatsReply struct {
	// ByState counts pipeline items per Item* state.
	ByState map[string]int `json:"by_state"`
	// Published and Withdrawn count catalog assets.
	Published int `json:"published"`
	Withdrawn int `json:"withdrawn"`
	// LatestCursor is the newest catalog cursor.
	LatestCursor int64 `json:"latest_cursor"`
}
