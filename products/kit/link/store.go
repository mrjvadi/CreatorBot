package link

import (
	"context"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// NewPair is what the owner enters about a peer.
type NewPair struct {
	Address  string
	Product  string
	Username string
	Label    string
}

// Issued is a key shown once: the id the peer must be told with it.
type Issued struct {
	KeyID uint16
	Key   linkv1.Key
}

// Store keeps the pairings of one bot instance. Keys are sealed at rest and
// leave a Store only through Create, Rotate, Key and Signing.
type Store interface {
	// List is every pairing, oldest first.
	List(ctx context.Context) ([]Pair, error)
	// Get is one pairing; pgstore.ErrNotFound when there is none.
	Get(ctx context.Context, address string) (Pair, error)
	// Create is the provider side: it pairs with p, makes a key and returns
	// it in plain once. pgstore.ErrConflict when already paired.
	Create(ctx context.Context, p NewPair) (Pair, Issued, error)
	// Put is the consumer side: it stores a key received from a provider,
	// replacing any earlier one, and marks the pairing connected.
	Put(ctx context.Context, p NewPair, in Issued) (Pair, error)
	// Confirm marks the peer as holding the newest key: a pending key
	// becomes the current one and the old key stops working.
	Confirm(ctx context.Context, address string) (Pair, error)
	// Rotate makes a new key that is valid next to the current one until
	// Confirm.
	Rotate(ctx context.Context, address string) (Pair, Issued, error)
	// Delete removes the pairing and its keys.
	Delete(ctx context.Context, address string) error
	// Key is the key with this id, for verifying a message from address:
	// the current key or the pending one.
	Key(ctx context.Context, address string, keyID uint16) (Pair, linkv1.Key, error)
	// Signing is the key to sign with towards address: the current one.
	Signing(ctx context.Context, address string) (Pair, linkv1.Key, error)
	// Touch records an exchange with a verified peer. An empty username and
	// a zero at leave those fields as they are; errText replaces the last
	// error (empty means the exchange worked). Repeats within a minute that
	// change nothing are not written.
	Touch(ctx context.Context, address, username string, at time.Time, errText string) error
}
