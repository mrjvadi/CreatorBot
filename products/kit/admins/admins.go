// Package admins is the rule every product follows when its admins change each
// other, and the transaction that applies it. A product brings its own
// permission set (a small struct of flags, stored in its own columns); the
// rule is the same everywhere: nobody gives or takes more than they hold, the
// owner is fixed, and nobody removes themselves.
//
// Pure except Change, which only talks to the Tx it is given, and Handlers
// (http.go), the panel API every product serves the same way.
package admins

import "errors"

// Permission names one thing an admin may do.
type Permission string

// Perms is a product's permission set. Has reports one permission.
type Perms interface {
	Has(Permission) bool
}

// Admin is one person with permissions; P is the product's set.
type Admin[P Perms] struct {
	TelegramID int64
	IsOwner    bool
	Perms      P
}

// Can reports whether a holds perm; the owner holds everything, whatever the
// flags say.
func (a Admin[P]) Can(perm Permission) bool { return a.IsOwner || a.Perms.Has(perm) }

// Effective is the permissions a really holds: full (every permission of the
// product) for the owner, whatever the flags say.
func (a Admin[P]) Effective(full P) P {
	if a.IsOwner {
		return full
	}
	return a.Perms
}

// Refusals of Authorize.
var (
	// ErrNotAllowed: the actor lacks the manage permission, or would give or
	// take away more than they hold.
	ErrNotAllowed = errors.New("admin: not allowed to change this admin")
	// ErrOwnerFixed: the owner is never changed from inside.
	ErrOwnerFixed = errors.New("admin: the owner cannot be changed")
	// ErrSelf: nobody removes themselves.
	ErrSelf = errors.New("admin: an admin cannot remove themselves")
)

// Rules is a product's permission catalog and which permission lets an admin
// manage the others.
type Rules[P Perms] struct {
	// Catalog lists every permission of the product.
	Catalog []Permission
	// Manage is the permission to add, change and remove admins.
	Manage Permission
}

// Covers reports whether held has every permission that want has.
func (r Rules[P]) Covers(held, want P) bool {
	for _, perm := range r.Catalog {
		if want.Has(perm) && !held.Has(perm) {
			return false
		}
	}
	return true
}

// Authorize decides whether actor may set target to perms (nil: remove them).
// exists says whether target is already an admin; target is the stored row
// then. The rule, the same for adding, changing and removing: the actor needs
// the manage permission, the owner is never touched, and the actor must hold
// at least everything they give AND everything the target holds now, so a
// manager can neither hand out nor strip rights they do not have themselves.
// The owner holds every permission.
func (r Rules[P]) Authorize(actor, target Admin[P], exists bool, perms *P) error {
	if !actor.Can(r.Manage) {
		return ErrNotAllowed
	}
	if exists && target.IsOwner {
		return ErrOwnerFixed
	}
	if perms == nil && actor.TelegramID == target.TelegramID {
		return ErrSelf
	}
	if actor.IsOwner {
		return nil
	}
	if perms != nil && !r.Covers(actor.Perms, *perms) {
		return ErrNotAllowed
	}
	if exists && !r.Covers(actor.Perms, target.Perms) {
		return ErrNotAllowed
	}
	return nil
}
