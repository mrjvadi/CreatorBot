package expirybackup

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mrjvadi/products/kit/secretbox"
	"strings"
	"testing"
	"time"
)

type fakeSender struct {
	chatID, filename, caption string
	data                      []byte
}

func (f *fakeSender) SendDocument(_ context.Context, chatID, filename string, data []byte, caption string) error {
	f.chatID, f.filename, f.caption, f.data = chatID, filename, caption, data
	return nil
}

func testTelegram(t *testing.T, scope Scope) (*TelegramBackup, *fakeSender) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	return &TelegramBackup{
		Scope: scope, ChatID: "-100123", Sender: sender, Box: testBox(t),
		SignKey: priv, VerifyKey: pub,
		AllowInMemoryApplied: true,
		Now:                  func() time.Time { return time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC) },
	}, sender
}

// restorerOf is the restore-target twin: same scope/box/verify key,
// never the signing key (key separation).
func restorerOf(tb *TelegramBackup) *TelegramBackup {
	return &TelegramBackup{Scope: tb.Scope, ChatID: tb.ChatID, Sender: tb.Sender,
		Box: tb.Box, VerifyKey: tb.VerifyKey, Now: tb.Now, Applied: tb.Applied, AllowInMemoryApplied: tb.AllowInMemoryApplied}
}

func TestTelegramDeliverCaptionHashAndRestore(t *testing.T) {
	ctx := context.Background()
	scope := Scope{Kind: ScopeInstance, InstanceID: "inst-1", Bot: "uploader"}
	tb, sender := testTelegram(t, scope)
	bot := &fakeBot{users: map[string]int64{"u1": 500}}
	snap, _ := bot.Snapshot(ctx)
	hash, err := tb.Deliver(ctx, snap)
	if err != nil {
		t.Fatal(err)
	}
	if sender.chatID != "-100123" || !strings.Contains(sender.caption, hash) ||
		!strings.Contains(sender.caption, "scope: instance") ||
		!strings.Contains(sender.caption, "version: 1") {
		t.Fatalf("caption/destination wrong: %q %q", sender.chatID, sender.caption)
	}
	parsed, err := ParseCaptionHash(sender.caption)
	if err != nil || parsed != hash {
		t.Fatalf("caption hash parse: %q %v", parsed, err)
	}
	// Restore into a fresh instance from file + caption hash.
	fresh := &fakeBot{users: map[string]int64{}}
	if err := restorerOf(tb).RestoreFile(ctx, sender.data, parsed, fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.users["u1"] != 500 {
		t.Fatalf("restore lost data: %v", fresh.users)
	}
	// Replay same file: idempotent, money never doubles.
	if err := restorerOf(tb).RestoreFile(ctx, sender.data, parsed, fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.users["u1"] != 500 {
		t.Fatalf("replay doubled money: %v", fresh.users)
	}
}

func TestTelegramTamperAndHashMismatchRefused(t *testing.T) {
	ctx := context.Background()
	scope := Scope{Kind: ScopeInstance, InstanceID: "inst-1", Bot: "uploader"}
	tb, sender := testTelegram(t, scope)
	hash, err := tb.Deliver(ctx, []byte(`{"u1":500}`))
	if err != nil {
		t.Fatal(err)
	}
	fresh := &fakeBot{users: map[string]int64{}}
	// Wrong caption hash.
	if err := restorerOf(tb).RestoreFile(ctx, sender.data, strings.Repeat("0", 64), fresh); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("hash mismatch: %v", err)
	}
	// Tampered file byte (hash no longer matches).
	tampered := append([]byte(nil), sender.data...)
	tampered[len(tampered)-1] ^= 0xff
	if err := restorerOf(tb).RestoreFile(ctx, tampered, hash, fresh); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("tamper: %v", err)
	}
	// Attacker recomputes caption hash for tampered file: signature /
	// cipher hash still refuses it.
	sum := sha256Hex(tampered)
	if err := restorerOf(tb).RestoreFile(ctx, tampered, sum, fresh); err == nil {
		t.Fatal("tampered file with recomputed hash restored")
	}
	if len(fresh.users) != 0 {
		t.Fatalf("refused restore changed data: %v", fresh.users)
	}
}

func TestTelegramWrongScopeAndPlatformScope(t *testing.T) {
	ctx := context.Background()
	inst := Scope{Kind: ScopeInstance, InstanceID: "inst-1", Bot: "uploader"}
	tb, sender := testTelegram(t, inst)
	hash, err := tb.Deliver(ctx, []byte(`{"u1":1}`))
	if err != nil {
		t.Fatal(err)
	}
	// Same keys, different instance target: refused.
	other := &TelegramBackup{Scope: Scope{Kind: ScopeInstance, InstanceID: "inst-2", Bot: "uploader"},
		ChatID: tb.ChatID, Sender: tb.Sender, Box: tb.Box, VerifyKey: tb.VerifyKey, Now: tb.Now, AllowInMemoryApplied: true}
	if err := other.RestoreFile(ctx, sender.data, hash, &fakeBot{users: map[string]int64{}}); !errors.Is(err, ErrWrongScope) {
		t.Fatalf("wrong instance: %v", err)
	}
	// Platform-level backup restores only at platform scope.
	plat, platSender := testTelegram(t, Scope{Kind: ScopePlatform})
	phash, err := plat.Deliver(ctx, []byte(`{"platform":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(platSender.caption, "scope: platform") {
		t.Fatalf("platform caption: %q", platSender.caption)
	}
	var got []byte
	restorer := restorerFunc(func(_ context.Context, data []byte, _ RestoreMeta) error {
		got = data
		return nil
	})
	if err := restorerOf(plat).RestoreFile(ctx, platSender.data, phash, restorer); err != nil {
		t.Fatal(err)
	}
	var doc map[string]bool
	if err := json.Unmarshal(got, &doc); err != nil || !doc["platform"] {
		t.Fatalf("platform restore data: %s %v", got, err)
	}
	// Instance target must refuse the platform file.
	instTarget := &TelegramBackup{Scope: inst, ChatID: plat.ChatID, Sender: plat.Sender,
		Box: plat.Box, VerifyKey: plat.VerifyKey, Now: plat.Now, AllowInMemoryApplied: true}
	if err := instTarget.RestoreFile(ctx, platSender.data, phash, restorer); !errors.Is(err, ErrWrongScope) {
		t.Fatalf("platform file into instance: %v", err)
	}
}

type restorerFunc func(ctx context.Context, data []byte, meta RestoreMeta) error

func (f restorerFunc) RestoreSnapshot(ctx context.Context, data []byte, meta RestoreMeta) error {
	return f(ctx, data, meta)
}

func sha256Hex(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func TestTelegramConcurrentAndRestartReplayDurable(t *testing.T) {
	ctx := context.Background()
	scope := Scope{Kind: ScopeInstance, InstanceID: "inst-1", Bot: "uploader"}
	tb, sender := testTelegram(t, scope)
	store := &FileAppliedStore{Path: t.TempDir() + "/applied.json"}
	tb.Applied = store
	hash, err := tb.Deliver(ctx, []byte(`{"u1":500}`))
	if err != nil {
		t.Fatal(err)
	}
	fresh := &fakeBot{users: map[string]int64{}}
	r := restorerOf(tb)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { errs <- r.RestoreFile(ctx, sender.data, hash, fresh) }()
	}
	for i := 0; i < 8; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if fresh.users["u1"] != 500 {
		t.Fatalf("concurrent replay doubled: %v", fresh.users)
	}
	// Restart: brand-new restorer, same durable store, replay refused
	// as already applied even into a money-holding instance.
	restarted := restorerOf(tb)
	restarted.Applied = &FileAppliedStore{Path: store.Path}
	other := &fakeBot{users: map[string]int64{"u9": 1}}
	if err := restarted.RestoreFile(ctx, sender.data, hash, other); err != nil {
		t.Fatal(err)
	}
	if other.users["u1"] != 0 {
		t.Fatalf("restart replay restored again: %v", other.users)
	}
	// Signing key on restore target is refused (key separation).
	if err := tb.RestoreFile(ctx, sender.data, hash, fresh); err == nil {
		t.Fatal("restore with signing key accepted")
	}
	// Per-scope derived keys differ across scopes.
	master := strings.Repeat("ab", 32)
	k1, err1 := ScopedKeyHex(master, scope)
	k2, err2 := ScopedKeyHex(master, Scope{Kind: ScopePlatform})
	if err1 != nil || err2 != nil || k1 == k2 {
		t.Fatalf("scoped keys: %v %v", err1, err2)
	}
	// Scope id injection refused.
	bad := Scope{Kind: ScopeInstance, InstanceID: "a\nb", Bot: "uploader"}
	if err := bad.validate(); err == nil {
		t.Fatal("newline scope id accepted")
	}
}

func TestTelegramWrongKeyDoesNotBurnClaim(t *testing.T) {
	ctx := context.Background()
	scope := Scope{Kind: ScopeInstance, InstanceID: "inst-1", Bot: "uploader"}
	tb, sender := testTelegram(t, scope)
	store := &FileAppliedStore{Path: t.TempDir() + "/applied.json"}
	tb.Applied = store
	hash, err := tb.Deliver(ctx, []byte(`{"u1":500}`))
	if err != nil {
		t.Fatal(err)
	}
	wrong := restorerOf(tb)
	wrongKey, err := ScopedKeyHex(strings.Repeat("cd", 32), scope)
	if err != nil {
		t.Fatal(err)
	}
	wrongBox, err := secretbox.New(wrongKey)
	if err != nil {
		t.Fatal(err)
	}
	wrong.Box = wrongBox
	fresh := &fakeBot{users: map[string]int64{}}
	if err := wrong.RestoreFile(ctx, sender.data, hash, fresh); err == nil {
		t.Fatal("wrong-key restore accepted")
	}
	// Fixed-key retry must restore, not silently no-op.
	right := restorerOf(tb)
	if err := right.RestoreFile(ctx, sender.data, hash, fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.users["u1"] != 500 {
		t.Fatalf("fixed-key retry did not restore: %v", fresh.users)
	}
}

func TestFileAppliedStoreDistinctObjectsOneClaim(t *testing.T) {
	path := t.TempDir() + "/applied.json"
	results := make(chan bool, 16)
	for i := 0; i < 16; i++ {
		go func() {
			claimed, err := (&FileAppliedStore{Path: path}).ClaimApplied("backup-1")
			if err != nil {
				t.Error(err)
			}
			results <- claimed
		}()
	}
	wins := 0
	for i := 0; i < 16; i++ {
		if <-results {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("claimed winners = %d, want exactly 1", wins)
	}
}
