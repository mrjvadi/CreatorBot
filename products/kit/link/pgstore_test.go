package link

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
	"github.com/mrjvadi/products/kit/secretbox"
)

func newPair(instance string) NewPair {
	return NewPair{Address: AddressOf(instance), Product: "member", Username: "member_bot", Label: "my member"}
}

func newStore(t *testing.T) (*PGStore, testdb.DB) {
	t.Helper()
	db := newDB(t)
	return NewPGStore(tenantPool(t, db, "inst-a"), testBox(t, "a")), db
}

func TestTheSchemaOfTheMigrationMatchesWhatTheStoreExpects(t *testing.T) {
	db := newDB(t)
	AssertSchema(t, tenantPool(t, db, "inst-a"))
}

func TestACreatedKeyIsReturnedOnceSealedAtRestAndNeverPartOfAPair(t *testing.T) {
	st, db := newStore(t)
	ctx := t.Context()
	p, in, err := st.Create(ctx, newPair("peer"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Role != Provider || p.KeyID != 1 || in.KeyID != 1 || p.ConnectedAt != nil {
		t.Fatalf("%+v %+v", p, in)
	}
	_, got, err := st.Key(ctx, p.Address, 1)
	if err != nil || got != in.Key {
		t.Fatalf("the stored key differs from the issued one: %v", err)
	}
	c, err := pgx.Connect(ctx, db.OwnerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var raw []byte
	if err := c.QueryRow(ctx, `select key_sealed from bot_links`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, in.Key[:]) || bytes.Contains(raw, []byte(linkv1.EncodeKey(in.Key))) {
		t.Fatal("the key is stored in plain")
	}
}

func TestWithoutAnEncryptionKeyNoPairingIsWritten(t *testing.T) {
	db := newDB(t)
	st := NewPGStore(tenantPool(t, db, "inst-a"), &secretbox.Box{})
	if _, _, err := st.Create(t.Context(), newPair("peer")); !errors.Is(err, secretbox.ErrNoKey) {
		t.Fatalf("got %v", err)
	}
	if ps, err := st.List(t.Context()); err != nil || len(ps) != 0 {
		t.Fatalf("%v %v", ps, err)
	}
}

func TestAKeyDoesNotOpenWhereItWasNotSealed(t *testing.T) {
	st, db := newStore(t)
	ctx := t.Context()
	p, _, err := st.Create(ctx, newPair("peer"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, db.OwnerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	other := AddressOf("another")
	if _, err := c.Exec(ctx, `update bot_links set address = $1`, other); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Signing(ctx, other); err == nil {
		t.Fatal("a row moved to another address still opened")
	}
	wrong := NewPGStore(tenantPool(t, db, "inst-a"), testBox(t, "b"))
	if _, err := c.Exec(ctx, `update bot_links set address = $1`, p.Address); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wrong.Signing(ctx, p.Address); err == nil {
		t.Fatal("another encryption key opened it")
	}
}

func TestPairingTwiceIsAConflictAndConcurrentOnesLeaveExactlyOne(t *testing.T) {
	st, _ := newStore(t)
	var won, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := st.Create(t.Context(), newPair("peer"))
			switch {
			case err == nil:
				won.Add(1)
			case errors.Is(err, pgstore.ErrConflict):
				conflicts.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 || conflicts.Load() != 7 {
		t.Fatalf("won %d conflicts %d", won.Load(), conflicts.Load())
	}
}

func TestARotatedKeyWorksNextToTheOldOneUntilItIsConfirmed(t *testing.T) {
	st, _ := newStore(t)
	ctx := t.Context()
	p, first, err := st.Create(ctx, newPair("peer"))
	if err != nil {
		t.Fatal(err)
	}
	rp, second, err := st.Rotate(ctx, p.Address)
	if err != nil || !rp.Rotating || second.KeyID != 2 || second.Key == first.Key {
		t.Fatalf("%+v %+v %v", rp, second, err)
	}
	for _, c := range []Issued{first, second} {
		if _, k, err := st.Key(ctx, p.Address, c.KeyID); err != nil || k != c.Key {
			t.Fatalf("key %d must verify while rotating: %v", c.KeyID, err)
		}
	}
	if _, k, err := st.Signing(ctx, p.Address); err != nil || k != first.Key {
		t.Fatal("signing must stay on the current key until the peer confirms")
	}
	cp, err := st.Confirm(ctx, p.Address)
	if err != nil || cp.Rotating || cp.KeyID != 2 || cp.ConnectedAt == nil {
		t.Fatalf("%+v %v", cp, err)
	}
	if _, _, err := st.Key(ctx, p.Address, 1); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatalf("the old key must stop working: %v", err)
	}
	if _, k, err := st.Signing(ctx, p.Address); err != nil || k != second.Key {
		t.Fatal("the new key is the current one now")
	}
}

func TestRotatingAgainBeforeConfirmReplacesThePendingKeyAndConcurrentRotationsStayConsistent(t *testing.T) {
	st, _ := newStore(t)
	ctx := t.Context()
	p, _, err := st.Create(ctx, newPair("peer"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := st.Rotate(ctx, p.Address); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := st.Get(ctx, p.Address)
	if err != nil || !got.Rotating || got.KeyID != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := st.Confirm(ctx, p.Address); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Signing(ctx, p.Address); err != nil {
		t.Fatalf("after confirming, the key must open: %v", err)
	}
}

func TestAConsumerStoresTheReceivedKeyAndANewOneReplacesIt(t *testing.T) {
	st, _ := newStore(t)
	ctx := t.Context()
	k1, _ := linkv1.NewKey()
	k2, _ := linkv1.NewKey()
	p, err := st.Put(ctx, newPair("prov"), Issued{KeyID: 7, Key: k1})
	if err != nil || p.Role != Consumer || p.KeyID != 7 || p.ConnectedAt == nil {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := st.Put(ctx, newPair("prov"), Issued{KeyID: 8, Key: k2}); err != nil {
		t.Fatal(err)
	}
	if _, k, err := st.Signing(ctx, p.Address); err != nil || k != k2 {
		t.Fatal("the new key must replace the old")
	}
	if _, _, err := st.Key(ctx, p.Address, 7); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("the replaced key still verifies")
	}
}

func TestTouchRefreshesTheUsernameAndTheLastErrorAndLeavesWhatItWasNotGiven(t *testing.T) {
	st, _ := newStore(t)
	ctx := t.Context()
	p, _, _ := st.Create(ctx, newPair("peer"))
	at := time.Now().UTC().Truncate(time.Millisecond)
	if err := st.Touch(ctx, p.Address, "new_name", at, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Get(ctx, p.Address)
	if got.Username != "new_name" || got.LastSeenAt == nil || !got.LastSeenAt.Equal(at) {
		t.Fatalf("%+v", got)
	}
	if err := st.Touch(ctx, p.Address, "", time.Time{}, "no_answer"); err != nil {
		t.Fatal(err)
	}
	got, _ = st.Get(ctx, p.Address)
	if got.Username != "new_name" || got.LastError != "no_answer" || !got.LastSeenAt.Equal(at) {
		t.Fatalf("a failed call must keep the name and the last seen time: %+v", got)
	}
	if err := st.Touch(ctx, p.Address, "", at.Add(2*time.Minute), ""); err != nil {
		t.Fatal(err)
	}
	got, _ = st.Get(ctx, p.Address)
	if got.LastError != "" || !got.LastSeenAt.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("%+v", got)
	}
	if err := st.Touch(ctx, AddressOf("nobody"), "x", at, ""); err != nil {
		t.Fatalf("touching a stranger must be harmless: %v", err)
	}
}

func TestDeleteRemovesThePairingAndAMissingOneIsNotFound(t *testing.T) {
	st, _ := newStore(t)
	ctx := t.Context()
	p, _, _ := st.Create(ctx, newPair("peer"))
	if err := st.Delete(ctx, p.Address); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, p.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := st.Get(ctx, p.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestAnInstanceNeverSeesAnotherInstancesPairings(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()
	a := NewPGStore(tenantPool(t, db, "inst-a"), testBox(t, "a"))
	b := NewPGStore(tenantPool(t, db, "inst-b"), testBox(t, "a"))
	pa, ia, err := a.Create(ctx, newPair("peer"))
	if err != nil {
		t.Fatal(err)
	}
	if ps, err := b.List(ctx); err != nil || len(ps) != 0 {
		t.Fatalf("b lists %v %v", ps, err)
	}
	if _, err := b.Get(ctx, pa.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("b read a's pairing")
	}
	if _, _, err := b.Key(ctx, pa.Address, 1); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("b read a's key")
	}
	if err := b.Delete(ctx, pa.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("b deleted a's pairing")
	}
	if _, err := b.Confirm(ctx, pa.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("b confirmed a's pairing")
	}
	if _, _, err := b.Rotate(ctx, pa.Address); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatal("b rotated a's pairing")
	}
	_ = b.Touch(ctx, pa.Address, "hijack", time.Now(), "x")
	if got, _ := a.Get(ctx, pa.Address); got.Username == "hijack" || got.LastError == "x" {
		t.Fatal("b touched a's pairing")
	}
	if _, _, err := b.Create(ctx, newPair("peer")); err != nil {
		t.Fatalf("the same peer in another instance is no conflict: %v", err)
	}
	if _, k, err := a.Key(ctx, pa.Address, 1); err != nil || k != ia.Key {
		t.Fatal("a's own key was disturbed")
	}
}
