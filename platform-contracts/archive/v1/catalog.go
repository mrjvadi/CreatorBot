// Package archivev1 is the contract of the platform's shared media archive.
//
// mediaarchive reads a source channel through a tgagent account, forwards each
// file once into one central group and keeps a catalog: asset ↔ (group chat,
// message ids) + metadata. A product that has opted in asks for the catalog
// incrementally and builds codes that REFERENCE those messages; it delivers
// with copyMessage, so a bot that opts in later needs nothing re-posted.
//
// # Why the answer is signed
//
// The reply tells bots which messages to copy to users. NATS here has no
// per-instance authorization, so any process on the bus could answer; a forged
// catalog would make every opted-in bot send an attacker's chosen messages. As
// with sponsorv1, the service signs with the platform Ed25519 key and the
// product refuses anything that does not verify. The signature covers the
// instance, the cursor the page starts after, the next cursor, the more flag,
// a hash of the items and the expiry, so a page cannot be replayed to another
// instance, for another cursor, trimmed, or after it expired.
package archivev1

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Subjects.
const (
	// SubjCatalog — query. A product asks for catalog changes after a cursor.
	// producer: product · consumer: mediaarchive · timeout: 5s · retry: safe
	SubjCatalog = "svc.v1.archive.catalog"

	// SubjQueue is mediaarchive's queue group.
	SubjQueue = "archive-workers"
)

// Limits.
const (
	// MaxMessageIDs is how many group messages one asset may span (an album).
	MaxMessageIDs = 10
	// MaxCaption is Telegram's caption limit.
	MaxCaption = 1024
	// MaxPage bounds one catalog page.
	MaxPage = 200
	// DefaultPage is used when a request leaves Limit zero.
	DefaultPage = 100
)

// Asset states in the catalog.
const (
	// StatePublished — the asset may be delivered.
	StatePublished = "published"
	// StateWithdrawn — it must be hidden and no longer delivered.
	StateWithdrawn = "withdrawn"
)

// Variants of one episode or film.
const (
	// VariantSub is the version with subtitles.
	VariantSub = "sub"
	// VariantDub is the dubbed version.
	VariantDub = "dub"
)

// Kinds of asset.
const (
	// KindFilm is a single film.
	KindFilm = "film"
	// KindSeries is one episode of a series.
	KindSeries = "series"
)

// CatalogRequest asks for what changed after Since.
type CatalogRequest struct {
	// Instance is the product instance asking; the answer is bound to it.
	Instance string `json:"instance"`
	// Since is the cursor of the last item the instance already has (0 = from
	// the start). Cursors only grow.
	Since int64 `json:"since"`
	// Limit is the page size (0 = DefaultPage, at most MaxPage).
	Limit int `json:"limit,omitempty"`
}

// Validate checks the request.
func (r CatalogRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Instance) == "":
		return fmt.Errorf("archivev1: instance is required")
	case r.Since < 0:
		return fmt.Errorf("archivev1: since cannot be negative")
	case r.Limit < 0 || r.Limit > MaxPage:
		return fmt.Errorf("archivev1: limit must be 0..%d", MaxPage)
	}
	return nil
}

// Item is one catalog entry. Year, Season and Episode are 0 when unknown.
type Item struct {
	// Asset is the stable id of the asset; it never changes, so a product can
	// derive a stable code slug from it.
	Asset string `json:"asset"`
	State string `json:"state"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
	// Season and Episode are set for a series.
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
	Quality string `json:"quality,omitempty"`
	// Variant tells two files of one episode apart: VariantSub (Persian
	// subtitles) or VariantDub (Persian dub). Empty when the source says
	// nothing, and then absent from the signed page.
	Variant string `json:"variant,omitempty"`
	// GroupKey names the title group the item belongs to: every episode and
	// quality of one series (or every quality of one film) shares it. Empty
	// from an older service. GroupTitle is how that group is called, so a
	// product can name one folder per title.
	GroupKey   string `json:"group_key,omitempty"`
	GroupTitle string `json:"group_title,omitempty"`
	// GroupChatID and MessageIDs are what a product copies from.
	GroupChatID int64  `json:"group_chat_id"`
	MessageIDs  []int  `json:"message_ids"`
	Caption     string `json:"caption,omitempty"`
	// Cursor is this item's position; it grows every time the item changes.
	Cursor int64 `json:"cursor"`
}

// Validate checks an item is deliverable (or, when withdrawn, identifiable).
func (i Item) Validate() error {
	if err := i.validateIdentity(); err != nil {
		return err
	}
	switch {
	case i.GroupChatID == 0:
		return fmt.Errorf("archivev1: item %s has no group chat", i.Asset)
	case len(i.MessageIDs) == 0 || len(i.MessageIDs) > MaxMessageIDs:
		return fmt.Errorf("archivev1: item %s must have 1..%d message ids", i.Asset, MaxMessageIDs)
	case utf8.RuneCountInString(i.Caption) > MaxCaption:
		return fmt.Errorf("archivev1: item %s: caption is longer than %d", i.Asset, MaxCaption)
	case i.Cursor <= 0:
		return fmt.Errorf("archivev1: item %s has no cursor", i.Asset)
	}
	for _, id := range i.MessageIDs {
		if id <= 0 {
			return fmt.Errorf("archivev1: item %s: message ids must be positive", i.Asset)
		}
	}
	return nil
}

func (i Item) validateIdentity() error {
	switch {
	case strings.TrimSpace(i.Asset) == "" || len(i.Asset) > 128:
		return fmt.Errorf("archivev1: item has no usable asset id")
	case i.State != StatePublished && i.State != StateWithdrawn:
		return fmt.Errorf("archivev1: item %s: unknown state %q", i.Asset, i.State)
	case i.Kind != KindFilm && i.Kind != KindSeries:
		return fmt.Errorf("archivev1: item %s: unknown kind %q", i.Asset, i.Kind)
	case strings.TrimSpace(i.Title) == "":
		return fmt.Errorf("archivev1: item %s has no title", i.Asset)
	case i.Year < 0 || i.Season < 0 || i.Episode < 0:
		return fmt.Errorf("archivev1: item %s: negative year, season or episode", i.Asset)
	}
	return nil
}
