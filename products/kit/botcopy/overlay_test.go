package botcopy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/bottext"
)

var errDown = errors.New("down")

type brokenStore struct {
	bottext.Store
	broken bool
}

func (b *brokenStore) Save(ctx context.Context, actor, version int64, ch map[string]bottext.Override) (bottext.Snapshot, error) {
	if b.broken {
		return bottext.Snapshot{}, errDown
	}
	return b.Store.Save(ctx, actor, version, ch)
}

type rig struct {
	rows     map[string]string
	markDown bool
	base     *brokenStore
	over     bottext.Store
}

func newRig() *rig {
	r := &rig{rows: map[string]string{"old.welcome": "قدیمی"}, base: &brokenStore{Store: bottext.NewMemStore(time.Now)}}
	r.over = Overlay(r.base, Old{
		Keys: map[string]string{"old.welcome": "welcome"},
		Read: func(context.Context) (map[string]string, error) { return r.rows, nil },
		Mark: func(_ context.Context, marks map[string]string) error {
			if r.markDown {
				return errDown
			}
			for k, v := range marks {
				r.rows[k] = v
			}
			return nil
		},
		Carry: func(_, v string) (string, bool) { return v, v != "" },
	})
	return r
}

// shown is the override in force, "" for the declared default.
func (r *rig) shown(t *testing.T) string {
	t.Helper()
	snap, err := r.over.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v := snap.Overrides["welcome"].Value; v != nil {
		return *v
	}
	return ""
}

func (r *rig) save(value *string) error {
	snap, err := r.base.Load(context.Background())
	if err != nil {
		return err
	}
	_, err = r.over.Save(context.Background(), 1, snap.Version, map[string]bottext.Override{"welcome": {Value: value}})
	return err
}

func TestAFailedSaveOfWordsKeepsTheOldOnes(t *testing.T) {
	r, mine := newRig(), "تازه"
	r.base.broken = true
	if err := r.save(&mine); !errors.Is(err, errDown) || r.shown(t) != "قدیمی" {
		t.Fatal(err, r.shown(t))
	}
}

func TestAFailedMarkAfterSavingLosesNothingAndAResetStillHolds(t *testing.T) {
	r, mine := newRig(), "تازه"
	r.markDown = true
	if err := r.save(&mine); err != nil || r.shown(t) != "تازه" {
		t.Fatal(err, r.shown(t))
	}
	// the reset cannot be marked, so nothing changes
	if err := r.save(nil); !errors.Is(err, errDown) || r.shown(t) != "تازه" {
		t.Fatal(err, r.shown(t))
	}
	r.markDown = false
	if err := r.save(nil); err != nil || r.shown(t) != "" || r.rows["old.welcome"] != "قدیمی" {
		t.Fatal(err, r.shown(t), r.rows)
	}
}

func TestAResetWhoseSaveFailsNeverBringsTheOldWordsBack(t *testing.T) {
	r := newRig()
	r.base.broken = true
	if err := r.save(nil); !errors.Is(err, errDown) || r.shown(t) != "" {
		t.Fatal(err, r.shown(t))
	}
}

func TestAStaleResetMarksNothing(t *testing.T) {
	r := newRig()
	_, err := r.over.Save(context.Background(), 1, 99, map[string]bottext.Override{"welcome": {}})
	if !errors.Is(err, bottext.ErrVersion) || r.shown(t) != "قدیمی" {
		t.Fatal(err, r.shown(t))
	}
}
