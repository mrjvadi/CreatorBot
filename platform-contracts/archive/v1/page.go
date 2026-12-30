package archivev1

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Page is one answer, and what the signature stands behind. It has no maps, so
// its JSON is deterministic.
type Page struct {
	// Instance the answer is for.
	Instance string `json:"instance"`
	// Since is the cursor the request named; the page holds items after it.
	Since int64 `json:"since"`
	// Items in cursor order.
	Items []Item `json:"items"`
	// Next is the cursor to ask with next time (the last item's cursor, or
	// Since when the page is empty).
	Next int64 `json:"next"`
	// More is true when the page was cut by the limit.
	More bool `json:"more"`
	// ExpiresAt is how long this answer may be used.
	ExpiresAt time.Time `json:"expires_at"`
}

// Validate checks the page.
func (p Page) Validate() error {
	if strings.TrimSpace(p.Instance) == "" {
		return fmt.Errorf("archivev1: page carries no instance")
	}
	if p.ExpiresAt.IsZero() {
		return fmt.Errorf("archivev1: page carries no expiry")
	}
	last := p.Since
	for _, it := range p.Items {
		if err := it.Validate(); err != nil {
			return err
		}
		if it.Cursor <= last {
			return fmt.Errorf("archivev1: items are not in cursor order after %d", p.Since)
		}
		last = it.Cursor
	}
	if p.Next < last {
		return fmt.Errorf("archivev1: next cursor %d is behind the last item %d", p.Next, last)
	}
	return nil
}

// PageReply is the signed answer.
type PageReply struct {
	Page      Page   `json:"page"`
	Signature []byte `json:"signature"`
}

// digest is the exact structure that is signed: the page header and a hash of
// the items, in that order.
type digest struct {
	Instance  string `json:"instance"`
	Since     int64  `json:"since"`
	Next      int64  `json:"next"`
	More      bool   `json:"more"`
	ItemsHash string `json:"items_sha256"`
	ExpiresAt string `json:"expires_at"`
}

func canonical(p Page) ([]byte, error) {
	items, err := json.Marshal(p.Items)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(items)
	return json.Marshal(digest{
		Instance: p.Instance, Since: p.Since, Next: p.Next, More: p.More,
		ItemsHash: hex.EncodeToString(sum[:]),
		// UTC and whole seconds so a signer and a verifier in other zones
		// produce the same bytes.
		ExpiresAt: p.ExpiresAt.UTC().Truncate(time.Second).Format(time.RFC3339),
	})
}

// Sign produces a reply the platform's key stands behind.
func Sign(key ed25519.PrivateKey, p Page) (PageReply, error) {
	if len(key) != ed25519.PrivateKeySize {
		return PageReply{}, fmt.Errorf("archivev1: no platform key to sign with")
	}
	if err := p.Validate(); err != nil {
		return PageReply{}, err
	}
	if p.Items == nil {
		p.Items = []Item{} // [] and null must not hash differently after a round trip
	}
	p.ExpiresAt = p.ExpiresAt.UTC().Truncate(time.Second)
	msg, err := canonical(p)
	if err != nil {
		return PageReply{}, fmt.Errorf("archivev1: encode: %w", err)
	}
	return PageReply{Page: p, Signature: ed25519.Sign(key, msg)}, nil
}

// Verify checks a reply is from the platform, for this instance, answers this
// cursor and has not expired. It returns the page to apply.
func Verify(key ed25519.PublicKey, reply PageReply, instance string, since int64, now time.Time) (Page, error) {
	switch {
	case len(key) != ed25519.PublicKeySize:
		return Page{}, fmt.Errorf("archivev1: no platform key to verify with")
	case len(reply.Signature) != ed25519.SignatureSize:
		return Page{}, fmt.Errorf("archivev1: reply is not signed")
	}
	if err := reply.Page.Validate(); err != nil {
		return Page{}, err
	}
	p := reply.Page
	if p.Items == nil {
		p.Items = []Item{}
	}
	msg, err := canonical(p)
	if err != nil {
		return Page{}, fmt.Errorf("archivev1: encode: %w", err)
	}
	if !ed25519.Verify(key, msg, reply.Signature) {
		return Page{}, fmt.Errorf("archivev1: signature does not verify: this answer is not from the platform")
	}
	switch {
	case p.Instance != instance:
		return Page{}, fmt.Errorf("archivev1: answer is for instance %q, not %q", p.Instance, instance)
	case p.Since != since:
		return Page{}, fmt.Errorf("archivev1: answer is for cursor %d, not %d", p.Since, since)
	case !now.Before(p.ExpiresAt):
		return Page{}, fmt.Errorf("archivev1: answer expired at %s", p.ExpiresAt.Format(time.RFC3339))
	}
	return p, nil
}
