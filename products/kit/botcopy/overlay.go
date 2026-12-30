package botcopy

import (
	"context"

	"github.com/mrjvadi/products/kit/bottext"
)

// OwnPrefix marks a key the owner has saved or reset on the texts page, so the
// older setting of the same text no longer counts.
const OwnPrefix = "bottext.own."

// Old is where earlier releases kept the owner's words.
type Old struct {
	// Keys maps each old setting that held words to its key on the texts page.
	Keys map[string]string
	// Read returns those settings and the marks (see Wanted).
	Read func(ctx context.Context) (map[string]string, error)
	// Mark writes marks; nil when the source cannot be written.
	Mark func(ctx context.Context, marks map[string]string) error
	// Carry is an old value in the page's form with the same meaning; false
	// when it says nothing of its own.
	Carry func(setting, value string) (string, bool)
}

// Wanted names every setting Read has to return for keys (old setting -> key).
func Wanted(keys map[string]string) []string {
	out := make([]string, 0, 2*len(keys))
	for setting, key := range keys {
		out = append(out, setting, OwnPrefix+key)
	}
	return out
}

// overlay is the texts page's own tables laid over the old settings. An old
// value counts until its key is saved on the page; it is never changed here, so
// an older release keeps its wording.
type overlay struct {
	bottext.Store
	old Old
}

// Overlay reads base with what old says beneath it.
func Overlay(base bottext.Store, old Old) bottext.Store { return &overlay{Store: base, old: old} }

// Load implements bottext.Store.
func (s *overlay) Load(ctx context.Context) (bottext.Snapshot, error) {
	snap, err := s.Store.Load(ctx)
	if err != nil {
		return snap, err
	}
	rows, err := s.old.Read(ctx)
	if err != nil {
		return snap, err
	}
	for setting, key := range s.old.Keys {
		if _, mine := snap.Overrides[key]; mine || rows[OwnPrefix+key] != "" {
			continue
		}
		if v, ok := s.old.Carry(setting, rows[setting]); ok {
			if snap.Overrides == nil {
				snap.Overrides = map[string]bottext.Override{}
			}
			snap.Overrides[key] = bottext.Override{Value: &v}
		}
	}
	return snap, nil
}

// Save implements bottext.Store. A reset is marked before it is saved: it
// removes the override, so without the mark already there a failure between the
// two writes would bring the old words back. Words and hidden buttons are
// marked after: the override wins over the old row by itself, so a failed save
// leaves the old words showing and a failed mark loses nothing (a later reset
// marks first).
func (s *overlay) Save(ctx context.Context, actor, version int64, changes map[string]bottext.Override) (bottext.Snapshot, error) {
	resets, rest := s.marks(changes)
	if len(resets) > 0 && s.old.Mark != nil {
		if err := s.current(ctx, version); err != nil {
			return bottext.Snapshot{}, err
		}
		if err := s.old.Mark(ctx, resets); err != nil {
			return bottext.Snapshot{}, err
		}
	}
	if _, err := s.Store.Save(ctx, actor, version, changes); err != nil {
		return bottext.Snapshot{}, err
	}
	if len(rest) > 0 && s.old.Mark != nil {
		_ = s.old.Mark(ctx, rest) // the save stands; see above
	}
	return s.Load(ctx)
}

// current refuses a stale save before anything is marked.
func (s *overlay) current(ctx context.Context, version int64) error {
	snap, err := s.Store.Load(ctx)
	if err == nil && snap.Version != version {
		err = bottext.ErrVersion
	}
	return err
}

// marks splits the changed keys that had an old setting into resets and the rest.
func (s *overlay) marks(changes map[string]bottext.Override) (resets, rest map[string]string) {
	resets, rest = map[string]string{}, map[string]string{}
	for _, key := range s.old.Keys {
		o, changed := changes[key]
		switch {
		case !changed:
		case o.Value == nil && !o.Hidden:
			resets[OwnPrefix+key] = "1"
		default:
			rest[OwnPrefix+key] = "1"
		}
	}
	return resets, rest
}
