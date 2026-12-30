package archivev1

import (
	"fmt"
	"strings"
)

// MaxDecide bounds how many items one approve or reject names.
const MaxDecide = 500

// MaxTitle is the longest title, in bytes.
const MaxTitle = 300

// GroupHead is what every item of a title group shares.
type GroupHead struct {
	// GroupKey identifies the group; it changes when a fix renames it.
	GroupKey string `json:"group_key"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
	Year     int    `json:"year,omitempty"`
}

// ReviewItem is one file of a review group.
type ReviewItem struct {
	ID         int64  `json:"id"`
	PostID     int64  `json:"post_id"`
	Season     int    `json:"season,omitempty"`
	Episode    int    `json:"episode,omitempty"`
	Quality    string `json:"quality,omitempty"`
	Variant    string `json:"variant,omitempty"`
	Confidence int    `json:"confidence"`
	Reason     string `json:"reason,omitempty"`
	FileName   string `json:"file_name,omitempty"`
}

// ReviewGroup is one title waiting for a person: every season, episode and
// quality taken from the same posts under one card.
type ReviewGroup struct {
	GroupHead
	Items []ReviewItem `json:"items"`
}

// ReviewGroupsReply is a page of groups. Total counts groups; Files counts
// every item waiting.
type ReviewGroupsReply struct {
	Groups []ReviewGroup `json:"groups"`
	Total  int           `json:"total"`
	Files  int           `json:"files"`
}

// ReviewGroupsRequest lists the review queue by title.
type ReviewGroupsRequest struct {
	Admin
	Paging
}

// Validate checks the request.
func (r ReviewGroupsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	return r.Paging.validate()
}

// GroupFixRequest changes what a whole review group says about itself. Only
// the fields that are set change; season, episode and quality of each item
// stay as they are.
type GroupFixRequest struct {
	Admin
	GroupKey string `json:"group_key"`
	Title    string `json:"title,omitempty"`
	Kind     string `json:"kind,omitempty"`
	// Year 0 leaves the year alone; ClearYear removes it.
	Year      int  `json:"year,omitempty"`
	ClearYear bool `json:"clear_year,omitempty"`
}

// Validate checks the request.
func (r GroupFixRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(r.GroupKey) == "":
		return fmt.Errorf("archivev1: group_key is required")
	case r.Title == "" && r.Kind == "" && r.Year == 0 && !r.ClearYear:
		return fmt.Errorf("archivev1: nothing to change")
	case r.Title != "" && (strings.TrimSpace(r.Title) == "" || len(r.Title) > MaxTitle):
		return fmt.Errorf("archivev1: title must be 1..%d bytes", MaxTitle)
	case r.Kind != "" && r.Kind != KindFilm && r.Kind != KindSeries:
		return fmt.Errorf("archivev1: kind must be film or series")
	case r.Year < 0 || r.Year > 2100 || (r.Year > 0 && r.ClearYear):
		return fmt.Errorf("archivev1: year is not sensible")
	}
	return nil
}

// GroupFixReply is the group after the change, under its new key.
type GroupFixReply struct {
	Group ReviewGroup `json:"group"`
	// Merged is true when the new title joined a group that already existed.
	Merged bool `json:"merged,omitempty"`
}

// GroupDecideRequest approves or rejects items of one review group: the listed
// ones, or every item still waiting when All is set.
type GroupDecideRequest struct {
	Admin
	GroupKey string  `json:"group_key"`
	ItemIDs  []int64 `json:"item_ids,omitempty"`
	All      bool    `json:"all,omitempty"`
}

// Validate checks the request.
func (r GroupDecideRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(r.GroupKey) == "":
		return fmt.Errorf("archivev1: group_key is required")
	case r.All == (len(r.ItemIDs) > 0):
		return fmt.Errorf("archivev1: name the items or set all, not both and not neither")
	case len(r.ItemIDs) > MaxDecide:
		return fmt.Errorf("archivev1: at most %d items at a time", MaxDecide)
	}
	for _, id := range r.ItemIDs {
		if id <= 0 {
			return fmt.Errorf("archivev1: item ids must be positive")
		}
	}
	return nil
}

// GroupDecideReply says how many items changed state. Items already decided
// (or not in the group) are not counted, so a repeat answers zero.
type GroupDecideReply struct {
	Changed int `json:"changed"`
}

// AssetGroup is one title of the catalog with its seasons, episodes and
// qualities.
type AssetGroup struct {
	GroupHead
	Items []Item `json:"items"`
}

// AssetGroupsRequest searches the catalog by title.
type AssetGroupsRequest struct {
	Admin
	Paging
	Query string `json:"query,omitempty"`
	// State is published or withdrawn; empty means both.
	State string `json:"state,omitempty"`
}

// Validate checks the request.
func (r AssetGroupsRequest) Validate() error {
	if err := r.Admin.Validate(); err != nil {
		return err
	}
	if r.State != "" && r.State != StatePublished && r.State != StateWithdrawn {
		return fmt.Errorf("archivev1: unknown state")
	}
	return r.Paging.validate()
}

// AssetGroupsReply is a page of titles; Total counts titles.
type AssetGroupsReply struct {
	Groups []AssetGroup `json:"groups"`
	Total  int          `json:"total"`
}
