package admins

import (
	"context"
	"fmt"

	"github.com/mrjvadi/products/kit/pgstore"
)

var (
	// ErrNotFound: the actor is no admin (nothing is allowed), or a removal
	// names no admin. It is the store's own not-found error, so a product's
	// callers match one error everywhere.
	ErrNotFound = pgstore.ErrNotFound
	// ErrInvalid: the target id is not a person.
	ErrInvalid = pgstore.ErrInvalid
)

// Tx is one open database transaction on the admins table, written by the
// product (its columns, its tenant isolation).
type Tx[P Perms] interface {
	// Lock reads the admins with these ids FOR UPDATE, in id order, so two
	// concurrent changes cannot deadlock. Missing ids are simply absent.
	Lock(ctx context.Context, ids []int64) ([]Admin[P], error)
	// Delete removes one admin.
	Delete(ctx context.Context, id int64) error
	// Put adds or updates one admin's permissions and returns the stored row.
	Put(ctx context.Context, id int64, perms P, addedBy int64) (Admin[P], error)
	// Commit makes the change final.
	Commit(ctx context.Context) error
	// Rollback undoes it; calling it after Commit is harmless.
	Rollback(ctx context.Context) error
}

// Change lets actor set target to perms, or remove target when perms is nil,
// under r.Authorize. Both rows are locked and the rule is judged on what is
// stored at that moment, so an actor demoted a moment ago cannot finish what
// they started. The Tx is rolled back unless the change commits. The returned
// admin is the stored row, zero on removal.
func Change[P Perms](ctx context.Context, r Rules[P], tx Tx[P], actorID, targetID int64, perms *P) (out Admin[P], err error) {
	defer func() { _ = tx.Rollback(ctx) }()
	if targetID == 0 {
		return out, fmt.Errorf("%w: admin id", ErrInvalid)
	}
	actor, target, exists, err := lockPair(ctx, tx, actorID, targetID)
	if err != nil {
		return out, err
	}
	if err := r.Authorize(actor, target, exists, perms); err != nil {
		return out, err
	}
	switch {
	case perms == nil && !exists:
		return out, fmt.Errorf("change admin: %w", ErrNotFound)
	case perms == nil:
		err = tx.Delete(ctx, targetID)
	default:
		out, err = tx.Put(ctx, targetID, *perms, actorID)
	}
	if err != nil {
		return Admin[P]{}, fmt.Errorf("change admin: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Admin[P]{}, fmt.Errorf("change admin: %w", err)
	}
	return out, nil
}

// lockPair reads actor and target under lock. A missing actor is ErrNotFound;
// a missing target is not an error (exists false), so adding works.
func lockPair[P Perms](ctx context.Context, tx Tx[P], actorID, targetID int64) (actor, target Admin[P], exists bool, err error) {
	rows, err := tx.Lock(ctx, []int64{actorID, targetID})
	if err != nil {
		return actor, target, false, fmt.Errorf("change admin: %w", err)
	}
	foundActor := false
	for _, a := range rows {
		if a.TelegramID == actorID {
			actor, foundActor = a, true
		}
		if a.TelegramID == targetID {
			target, exists = a, true
		}
	}
	if !foundActor {
		return actor, target, false, fmt.Errorf("change admin: %w", ErrNotFound)
	}
	if !exists {
		target = Admin[P]{TelegramID: targetID}
	}
	return actor, target, exists, nil
}
