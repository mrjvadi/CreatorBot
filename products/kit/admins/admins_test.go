package admins_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/products/kit/admins"
)

// perms is a stand-in for a product's permission set.
type perms struct{ Read, Write, Manage, Money bool }

func (p perms) Has(x admins.Permission) bool {
	switch x {
	case "read":
		return p.Read
	case "write":
		return p.Write
	case "manage":
		return p.Manage
	case "money":
		return p.Money
	}
	return false
}

type admin = admins.Admin[perms]

var rules = admins.Rules[perms]{Catalog: []admins.Permission{"read", "write", "manage", "money"}, Manage: "manage"}

func manager(id int64, p perms) admin {
	p.Manage = true
	return admin{TelegramID: id, Perms: p}
}

func TestAnAdminChangesNoOneWithoutTheManagePermission(t *testing.T) {
	actor := admin{TelegramID: 2, Perms: perms{Read: true}}
	if err := rules.Authorize(actor, admin{TelegramID: 3}, false, &perms{}); !errors.Is(err, admins.ErrNotAllowed) {
		t.Fatal(err)
	}
}

func TestTheOwnerIsNeverChangedOrRemoved(t *testing.T) {
	owner := admin{TelegramID: 1, IsOwner: true}
	actor := manager(2, perms{Read: true, Write: true, Money: true})
	for _, p := range []*perms{nil, {}} {
		if err := rules.Authorize(actor, owner, true, p); !errors.Is(err, admins.ErrOwnerFixed) {
			t.Fatal(p, err)
		}
	}
}

func TestNobodyRemovesThemselves(t *testing.T) {
	actor := manager(2, perms{})
	if err := rules.Authorize(actor, actor, true, nil); !errors.Is(err, admins.ErrSelf) {
		t.Fatal(err)
	}
}

func TestAManagerNeverGivesOrTakesAwayMoreThanTheyHold(t *testing.T) {
	actor := manager(2, perms{Read: true})
	cases := []struct {
		name   string
		target admin
		exists bool
		perms  *perms
		ok     bool
	}{
		{"add with what they hold", admin{TelegramID: 3}, false, &perms{Read: true}, true},
		{"add with more", admin{TelegramID: 3}, false, &perms{Write: true}, false},
		{"change a weaker admin", admin{TelegramID: 3, Perms: perms{Read: true}}, true, &perms{}, true},
		{"change a stronger admin", admin{TelegramID: 3, Perms: perms{Money: true}}, true, &perms{Read: true}, false},
		{"remove a weaker admin", admin{TelegramID: 3, Perms: perms{Read: true}}, true, nil, true},
		{"remove a stronger admin", admin{TelegramID: 3, Perms: perms{Money: true}}, true, nil, false},
		{"remove an equal admin", manager(3, perms{Read: true}), true, nil, true},
		{"remove a stronger manager", manager(3, perms{Read: true, Write: true}), true, nil, false},
	}
	for _, c := range cases {
		err := rules.Authorize(actor, c.target, c.exists, c.perms)
		if (err == nil) != c.ok {
			t.Errorf("%s: got %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestTheOwnerMayChangeAnyAdmin(t *testing.T) {
	owner := admin{TelegramID: 1, IsOwner: true}
	target := manager(3, perms{Read: true, Write: true, Money: true})
	if err := rules.Authorize(owner, target, true, &perms{}); err != nil {
		t.Fatal(err)
	}
	if err := rules.Authorize(owner, target, true, nil); err != nil {
		t.Fatal(err)
	}
}

// memTx is an in-memory Tx that records what Change did to it.
type memTx struct {
	rows       map[int64]admin
	committed  bool
	rolledBack bool
	lockErr    error
}

func (m *memTx) Lock(_ context.Context, ids []int64) ([]admin, error) {
	if m.lockErr != nil {
		return nil, m.lockErr
	}
	var out []admin
	for _, id := range ids {
		if a, ok := m.rows[id]; ok {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memTx) Delete(_ context.Context, id int64) error { delete(m.rows, id); return nil }

func (m *memTx) Put(_ context.Context, id int64, p perms, _ int64) (admin, error) {
	a := admin{TelegramID: id, Perms: p}
	m.rows[id] = a
	return a, nil
}

func (m *memTx) Commit(context.Context) error   { m.committed = true; return nil }
func (m *memTx) Rollback(context.Context) error { m.rolledBack = true; return nil }

func TestAChangeCommitsOnlyWhatTheRuleAllows(t *testing.T) {
	ctx := context.Background()
	newTx := func() *memTx {
		return &memTx{rows: map[int64]admin{
			1: {TelegramID: 1, IsOwner: true},
			2: manager(2, perms{Read: true}),
			3: {TelegramID: 3, Perms: perms{Money: true}},
		}}
	}
	t.Run("an allowed add is stored and committed", func(t *testing.T) {
		tx := newTx()
		got, err := admins.Change(ctx, rules, tx, 2, 4, &perms{Read: true})
		if err != nil || !tx.committed || !got.Perms.Read || got.TelegramID != 4 {
			t.Fatal(got, err, tx.committed)
		}
	})
	t.Run("a refusal leaves everything as it was", func(t *testing.T) {
		tx := newTx()
		if _, err := admins.Change(ctx, rules, tx, 2, 3, &perms{}); !errors.Is(err, admins.ErrNotAllowed) {
			t.Fatal(err)
		}
		if tx.committed || !tx.rows[3].Perms.Money {
			t.Fatal("a refused change was applied")
		}
	})
	t.Run("removing is a delete", func(t *testing.T) {
		tx := newTx()
		tx.rows[5] = admin{TelegramID: 5, Perms: perms{Read: true}}
		if _, err := admins.Change(ctx, rules, tx, 2, 5, nil); err != nil || !tx.committed {
			t.Fatal(err)
		}
		if _, ok := tx.rows[5]; ok {
			t.Fatal("not removed")
		}
	})
	t.Run("an actor who is no admin gets not found", func(t *testing.T) {
		if _, err := admins.Change(ctx, rules, newTx(), 99, 4, &perms{}); !errors.Is(err, admins.ErrNotFound) {
			t.Fatal(err)
		}
	})
	t.Run("removing a stranger is not found", func(t *testing.T) {
		if _, err := admins.Change(ctx, rules, newTx(), 2, 77, nil); !errors.Is(err, admins.ErrNotFound) {
			t.Fatal(err)
		}
	})
	t.Run("id zero is invalid and the transaction is released", func(t *testing.T) {
		tx := newTx()
		if _, err := admins.Change(ctx, rules, tx, 2, 0, &perms{}); !errors.Is(err, admins.ErrInvalid) || !tx.rolledBack {
			t.Fatal(err)
		}
	})
	t.Run("a failing read is returned and nothing commits", func(t *testing.T) {
		tx := newTx()
		tx.lockErr = errors.New("db down")
		if _, err := admins.Change(ctx, rules, tx, 2, 4, &perms{}); err == nil || tx.committed {
			t.Fatal(err)
		}
	})
}

func TestTheOwnerReallyHoldsEverythingWhateverTheFlagsSay(t *testing.T) {
	full := perms{Read: true, Write: true, Manage: true, Money: true}
	if got := (admin{IsOwner: true}).Effective(full); got != full {
		t.Fatal(got)
	}
	if got := (admin{Perms: perms{Read: true}}).Effective(full); got != (perms{Read: true}) {
		t.Fatal(got)
	}
	if !(admin{IsOwner: true}).Can("money") || (admin{Perms: perms{Read: true}}).Can("money") {
		t.Fatal("Can must follow the owner flag and the set")
	}
}
