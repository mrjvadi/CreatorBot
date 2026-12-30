package vault

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/mrjvadi/tgagent/internal/home"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestRoundTrip(t *testing.T) {
	blob, err := Seal(key(1), PurposeSession, 42, []byte("secret-session"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("secret-session")) {
		t.Fatal("plaintext visible in blob")
	}
	uid, plain, err := Open(key(1), PurposeSession, blob)
	if err != nil || uid != 42 || string(plain) != "secret-session" {
		t.Fatalf("got %v %q %v", uid, plain, err)
	}
	// nonce is random: two seals differ
	b2, _ := Seal(key(1), PurposeSession, 42, []byte("secret-session"))
	if bytes.Equal(blob, b2) {
		t.Fatal("nonce reuse")
	}
}

func TestWrongKey(t *testing.T) {
	blob, _ := Seal(key(1), PurposeSession, 42, []byte("x"))
	if _, _, err := Open(key(2), PurposeSession, blob); err != ErrDecrypt {
		t.Fatalf("want ErrDecrypt, got %v", err)
	}
}

func TestWrongAAD(t *testing.T) {
	blob, _ := Seal(key(1), PurposeSession, 42, []byte("x"))
	// Replaying the blob under another account id must fail.
	forged := append([]byte(nil), blob...)
	forged[len(magic)+7] = 43
	if _, _, err := Open(key(1), PurposeSession, forged); err != ErrDecrypt {
		t.Fatalf("want ErrDecrypt, got %v", err)
	}
	// Corrupted ciphertext too.
	bad := append([]byte(nil), blob...)
	bad[len(bad)-1] ^= 1
	if _, _, err := Open(key(1), PurposeSession, bad); err != ErrDecrypt {
		t.Fatalf("want ErrDecrypt, got %v", err)
	}
	if _, _, err := Open(key(1), PurposeSession, []byte("junk")); err == nil {
		t.Fatal("junk accepted")
	}
}

func newHome(t *testing.T) home.Home {
	h := home.Home{Dir: t.TempDir() + "/h"}
	if err := h.Ensure(); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPurposeBinding(t *testing.T) {
	blob, _ := Seal(key(1), PurposeCreds, 42, []byte("x"))
	if _, _, err := Open(key(1), PurposeSession, blob); err != ErrDecrypt {
		t.Fatalf("creds blob opened as session: %v", err)
	}
}

func TestCredsRoundTrip(t *testing.T) {
	h := newHome(t)
	if err := SaveCreds(h, key(3), 5, 123, "hashvalue"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(h.Path("api.enc"))
	if bytes.Contains(raw, []byte("hashvalue")) {
		t.Fatal("api hash in clear")
	}
	id, hash, ok, err := LoadCreds(h, key(3))
	if err != nil || !ok || id != 123 || hash != "hashvalue" {
		t.Fatalf("%v %v %v %v", id, hash, ok, err)
	}
	if _, _, _, err := LoadCreds(h, key(4)); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestStoreCommitAndReload(t *testing.T) {
	t.Setenv("TGAGENT_KEY", "")
	h := newHome(t)
	k, err := LoadKey(h, true)
	if err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(h, k)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = st.StoreSession(ctx, []byte("sess"))
	if Exists(h) {
		t.Fatal("session written before commit")
	}
	if err := st.Commit(7); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(h.Path("session.enc"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	ki, _ := os.Stat(h.Path("key"))
	if ki.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", ki.Mode().Perm())
	}
	st2, err := NewStore(h, k)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := st2.LoadSession(ctx)
	if string(got) != "sess" || st2.UserID() != 7 {
		t.Fatalf("reload mismatch %q %d", got, st2.UserID())
	}
}

func TestLoosePermissionsRefused(t *testing.T) {
	t.Setenv("TGAGENT_KEY", "")
	h := newHome(t)
	k, _ := LoadKey(h, true)
	st, _ := NewStore(h, k)
	_ = st.StoreSession(context.Background(), []byte("s"))
	_ = st.Commit(1)

	if err := os.Chmod(h.Path("session.enc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(h, k); err == nil || !strings.Contains(err.Error(), "too permissive") {
		t.Fatalf("loose session accepted: %v", err)
	}
	_ = os.Chmod(h.Path("session.enc"), 0o600)
	if err := os.Chmod(h.Path("key"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(h, false); err == nil {
		t.Fatal("loose key accepted")
	}
	_ = os.Chmod(h.Path("key"), 0o600)
	if err := os.Chmod(h.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.CheckDir(); err == nil {
		t.Fatal("loose dir accepted")
	}
}

func TestEnvKeyAndMissingKey(t *testing.T) {
	h := newHome(t)
	t.Setenv("TGAGENT_KEY", strings.Repeat("ab", 32))
	k, err := LoadKey(h, false)
	if err != nil || len(k) != 32 {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.Path("key")); err == nil {
		t.Fatal("key file created despite env key")
	}
	t.Setenv("TGAGENT_KEY", "zz")
	if _, err := LoadKey(h, false); err == nil {
		t.Fatal("bad env key accepted")
	}
	t.Setenv("TGAGENT_KEY", "")
	if _, err := LoadKey(h, false); err == nil {
		t.Fatal("missing key not reported")
	}
}

func TestLockExclusive(t *testing.T) {
	h := newHome(t)
	l, err := h.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Lock(); err != home.ErrLocked {
		t.Fatalf("want ErrLocked, got %v", err)
	}
	l.Close()
	l2, err := h.Lock()
	if err != nil {
		t.Fatal(err)
	}
	l2.Close()
}
