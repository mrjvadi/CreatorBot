package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// The audit log and the notes cannot be emptied, so each test uses ids of its
// own instead of a clean table.
func testUser(n int) string {
	return fmt.Sprintf("user:%d", time.Now().UnixNano()%1_000_000_000_000+int64(n))
}

func TestPanelAdminsDenyByDefaultAndNobodyGrantsWhatTheyLack(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	owner, lead, junior := testUser(1), testUser(2), testUser(3)

	if p, err := s.PanelPermissions(ctx, junior); err != nil || len(p) != 0 {
		t.Fatalf("a stranger holds %v %v", p, err)
	}
	set := func(actor, target string, owner bool, perms ...string) error {
		return s.SetPanelAdmin(ctx, creatorv1.PanelAdminSetRequest{User: target, Permissions: perms, Actor: actor, ActorOwner: owner})
	}
	if err := set(owner, lead, true, creatorv1.PermAdmins, creatorv1.PermUsers); err != nil {
		t.Fatal(err)
	}
	if err := set(lead, junior, false, creatorv1.PermUsers); err != nil {
		t.Fatalf("granting a held permission: %v", err)
	}
	for name, err := range map[string]error{
		"a permission not held":    set(lead, junior, false, creatorv1.PermUsers, creatorv1.PermServers),
		"own permissions":          set(lead, lead, false, creatorv1.PermAdmins),
		"without the admins right": set(junior, lead, false, creatorv1.PermUsers),
	} {
		if !errors.Is(err, store.ErrNotAllowed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A permission the actor lacks cannot be taken away either.
	if err := set(owner, junior, true, creatorv1.PermServers); err != nil {
		t.Fatal(err)
	}
	remove := creatorv1.PanelAdminSetRequest{User: junior, Remove: true, Actor: lead}
	if err := s.SetPanelAdmin(ctx, remove); !errors.Is(err, store.ErrNotAllowed) {
		t.Fatalf("removing an admin who holds more: %v", err)
	}
	remove.Actor, remove.ActorOwner = owner, true
	if err := s.SetPanelAdmin(ctx, remove); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.PanelPermissions(ctx, junior); len(p) != 0 {
		t.Fatalf("a removed admin still holds %v", p)
	}
	admins, err := s.PanelAdmins(ctx)
	if err != nil || slices.ContainsFunc(admins, func(a creatorv1.PanelAdmin) bool { return a.User == junior }) {
		t.Fatalf("list after removal: %v %v", admins, err)
	}
	if err := s.SetPanelAdmin(ctx, remove); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}

	// Every change is in the log with what was before and after.
	page, err := s.PanelAudit(ctx, creatorv1.PanelAuditRequest{Actor: owner, Limit: 10})
	if err != nil || len(page.Items) != 3 || page.Items[0].Target != junior {
		t.Fatalf("audit: %+v %v", page.Items, err)
	}
	var before, after struct {
		Admin       bool
		Permissions []string
	}
	if json.Unmarshal(page.Items[0].Before, &before) != nil || json.Unmarshal(page.Items[0].After, &after) != nil ||
		!before.Admin || !slices.Equal(before.Permissions, []string{creatorv1.PermServers}) || after.Admin || len(after.Permissions) != 0 {
		t.Fatalf("before %s after %s", page.Items[0].Before, page.Items[0].After)
	}
	if !slices.Contains(page.Actions, creatorv1.PanelAuditAdminsSet) {
		t.Fatalf("actions: %v", page.Actions)
	}
	first, err := s.PanelAudit(ctx, creatorv1.PanelAuditRequest{Actor: owner, Limit: 2})
	if err != nil || len(first.Items) != 2 || first.NextBefore == 0 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	rest, err := s.PanelAudit(ctx, creatorv1.PanelAuditRequest{Actor: owner, Limit: 2, Before: first.NextBefore})
	if err != nil || len(rest.Items) != 1 || rest.NextBefore != 0 {
		t.Fatalf("second page: %+v %v", rest, err)
	}
}

func TestAuditAndNotesAreAppendOnly(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	user, author := testUser(4), testUser(5)
	if err := s.AddUserNote(ctx, user, author, "paid twice, checked"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPanelAudit(ctx, creatorv1.PanelAuditEntry{Actor: author, Action: "POST /x", Target: user}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"update panel_audit set actor = 'x'", "delete from panel_audit", "truncate panel_audit",
		"update user_notes set note = 'x'", "delete from user_notes", "truncate user_notes",
	} {
		if _, err := rawPool(t).Exec(ctx, q); err == nil {
			t.Errorf("%s was accepted", q)
		}
	}
	notes, err := s.UserNotes(ctx, user)
	if err != nil || len(notes) != 1 || notes[0].Author != author || notes[0].Note != "paid twice, checked" {
		t.Fatalf("notes: %+v %v", notes, err)
	}
	page, err := s.PanelAudit(ctx, creatorv1.PanelAuditRequest{Actor: author, Action: creatorv1.PanelAuditNoteAdd, Limit: 5})
	if err != nil || len(page.Items) != 1 || page.Items[0].Target != user {
		t.Fatalf("a note is logged: %+v %v", page.Items, err)
	}
}
