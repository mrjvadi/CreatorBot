// Package emojiv1 is how a product asks the platform to search Telegram's own
// custom emoji (only a user account can, so the platform does it). The answer
// carries public identifiers only: set names and custom emoji ids. A product
// turns them into pictures with its own bot token and learns nothing about the
// account that searched.
package emojiv1

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// SubjSearch is request/reply; the reply is errors/v1 Reply[SearchReply].
const SubjSearch = "svc.v1.emoji.search"

// Queue is the queue group of the service that answers.
const Queue = "emojisearch"

// What can be asked.
const (
	KindSets     = "sets"     // sets matching words
	KindEmoji    = "emoji"    // custom emoji for one plain emoji
	KindFeatured = "featured" // the sets Telegram features
)

// Reasons (errors/v1 DetailReason).
const (
	// ReasonOff — FailedPrecondition. No account may search.
	ReasonOff = "search_off"
	// ReasonLimited — ResourceExhausted. This bot asked too often.
	ReasonLimited = "limited"
)

// Limits.
const (
	MaxQuery = 64
	MaxSets  = 30
	MaxIDs   = 200
)

// SearchRequest is one question of one product instance.
type SearchRequest struct {
	Instance string `json:"instance"`
	Kind     string `json:"kind"`
	Query    string `json:"query,omitempty"`
}

// Validate checks the request.
func (r SearchRequest) Validate() error {
	if r.Instance == "" || len(r.Instance) > 128 {
		return fmt.Errorf("emojiv1: instance is required")
	}
	switch r.Kind {
	case KindFeatured:
		return nil
	case KindSets, KindEmoji:
		if strings.TrimSpace(r.Query) == "" || utf8.RuneCountInString(r.Query) > MaxQuery {
			return fmt.Errorf("emojiv1: query must be 1..%d characters", MaxQuery)
		}
		return nil
	}
	return fmt.Errorf("emojiv1: unknown kind")
}

// Set is a public custom emoji set.
type Set struct {
	Name  string `json:"name"` // of t.me/addemoji/<name>
	Title string `json:"title"`
	Count int    `json:"count"`
	// Cover is the custom emoji id shown for the set, "" when unknown.
	Cover string `json:"cover,omitempty"`
}

// SearchReply holds sets (sets, featured) or ids (emoji).
type SearchReply struct {
	Sets []Set    `json:"sets"`
	IDs  []string `json:"ids"`
}
