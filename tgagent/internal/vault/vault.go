// Package vault encrypts the Telegram session at rest.
//
// File layout of session.enc:
//
//	magic "TGS1" | user id (8 bytes, big endian) | nonce (12) | AES-256-GCM ciphertext
//
// The additional authenticated data is "tgagent/session/v1" plus the user id,
// so a blob cannot be replayed under another account id or reused as some
// other kind of encrypted data. The key never lives in the same file.
package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/gotd/td/session"

	"github.com/mrjvadi/tgagent/internal/home"
)

const (
	magic       = "TGS1"
	sessionFile = "session.enc"
	credsFile   = "api.enc"
	keyFile     = "key"

	// PurposeSession and PurposeCreds are bound into the AEAD additional data,
	// so a blob of one kind can never be opened as the other.
	PurposeSession = "tgagent/session/v1"
	PurposeCreds   = "tgagent/api-credentials/v1"
	headerLen      = len(magic) + 8
)

// ErrNoSession means nobody has logged in yet.
var ErrNoSession = errors.New("no session: run `tgagent login` in your own terminal first")

// ErrDecrypt is deliberately vague: it never says which part was wrong.
var ErrDecrypt = errors.New("session cannot be decrypted (wrong key, wrong account binding or corrupted file)")

func aad(purpose string, uid int64) []byte {
	b := make([]byte, 0, len(purpose)+8)
	b = append(b, purpose...)
	return binary.BigEndian.AppendUint64(b, uint64(uid))
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("key must be 32 bytes, got %d", len(key))
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// Seal encrypts plain for the given account.
func Seal(key []byte, purpose string, uid int64, plain []byte) ([]byte, error) {
	g, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, headerLen+len(nonce)+len(plain)+g.Overhead())
	out = append(out, magic...)
	out = binary.BigEndian.AppendUint64(out, uint64(uid))
	out = append(out, nonce...)
	return g.Seal(out, nonce, plain, aad(purpose, uid)), nil
}

// Owner reads the account id from a blob header without decrypting.
func Owner(blob []byte) (int64, error) {
	if len(blob) < headerLen || string(blob[:len(magic)]) != magic {
		return 0, ErrDecrypt
	}
	return int64(binary.BigEndian.Uint64(blob[len(magic):headerLen])), nil
}

// Open decrypts a blob and returns the account id it is bound to.
func Open(key []byte, purpose string, blob []byte) (int64, []byte, error) {
	uid, err := Owner(blob)
	if err != nil {
		return 0, nil, err
	}
	g, err := newGCM(key)
	if err != nil {
		return 0, nil, err
	}
	rest := blob[headerLen:]
	if len(rest) < g.NonceSize()+g.Overhead() {
		return 0, nil, ErrDecrypt
	}
	plain, err := g.Open(nil, rest[:g.NonceSize()], rest[g.NonceSize():], aad(purpose, uid))
	if err != nil {
		return 0, nil, ErrDecrypt
	}
	return uid, plain, nil
}

// ParseKey decodes a 64-char hex key.
func ParseKey(s string) ([]byte, error) {
	k, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != 32 {
		return nil, errors.New("TGAGENT_KEY / key file must be 32 bytes as 64 hex characters (generate: openssl rand -hex 32)")
	}
	return k, nil
}

// LoadKey returns the key from TGAGENT_KEY or the key file. With create, a
// missing key file is generated (0600). Without it a missing key is an error.
func LoadKey(h home.Home, create bool) ([]byte, error) {
	if v := os.Getenv("TGAGENT_KEY"); v != "" {
		return ParseKey(v)
	}
	p := h.Path(keyFile)
	if err := home.CheckFile(p, 0o077); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, errors.New("no encryption key: set TGAGENT_KEY or restore the key file")
		}
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := home.WriteAtomic(p, []byte(hex.EncodeToString(k)+"\n"), 0o600); err != nil {
			return nil, err
		}
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseKey(string(raw))
}

// Store is a gotd session.Storage that keeps the session encrypted on disk.
// Until Commit is called (after the first successful login, when the account
// id is known) the session only lives in memory.
type Store struct {
	h   home.Home
	key []byte

	mu   sync.Mutex
	uid  int64
	data []byte
}

// NewStore opens the store; it loads and verifies an existing session file.
func NewStore(h home.Home, key []byte) (*Store, error) {
	s := &Store{h: h, key: key}
	p := h.Path(sessionFile)
	if err := home.CheckFile(p, 0o077); err != nil {
		return nil, err
	}
	blob, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	uid, plain, err := Open(key, PurposeSession, blob)
	if err != nil {
		return nil, err
	}
	s.uid, s.data = uid, plain
	return s, nil
}

// Exists reports whether a session file is present.
func Exists(h home.Home) bool {
	_, err := os.Stat(h.Path(sessionFile))
	return err == nil
}

// ReadOwner returns the account id a session file is bound to.
func ReadOwner(h home.Home) (int64, error) {
	blob, err := os.ReadFile(h.Path(sessionFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0, ErrNoSession
	}
	if err != nil {
		return 0, err
	}
	return Owner(blob)
}

// Remove deletes the session and the stored API credentials.
func Remove(h home.Home) error {
	for _, f := range []string{sessionFile, credsFile} {
		if err := os.Remove(h.Path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// RemoveKeyFile deletes the generated key file (no-op if absent).
func RemoveKeyFile(h home.Home) error {
	err := os.Remove(h.Path(keyFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// KeyFromEnv is the daemon's key source: TGAGENT_KEY only, required. There is
// no key file: the key must not live on the same disk as the sessions.
func KeyFromEnv() ([]byte, error) {
	v := os.Getenv("TGAGENT_KEY")
	if v == "" {
		return nil, errors.New("TGAGENT_KEY is required (64 hex characters, e.g. openssl rand -hex 32)")
	}
	return ParseKey(v)
}

// KeySource says where the key comes from: "env" or "file".
func KeySource() string {
	if os.Getenv("TGAGENT_KEY") != "" {
		return "env"
	}
	return "file"
}

type creds struct {
	APIID   int    `json:"api_id"`
	APIHash string `json:"api_hash"`
}

// SaveCreds stores api_id/api_hash encrypted, bound to the account.
func SaveCreds(h home.Home, key []byte, uid int64, apiID int, apiHash string) error {
	raw, _ := json.Marshal(creds{apiID, apiHash})
	blob, err := Seal(key, PurposeCreds, uid, raw)
	if err != nil {
		return err
	}
	return home.WriteAtomic(h.Path(credsFile), blob, 0o600)
}

// LoadCreds reads the stored credentials; ok is false when none are stored.
func LoadCreds(h home.Home, key []byte) (apiID int, apiHash string, ok bool, err error) {
	p := h.Path(credsFile)
	if err := home.CheckFile(p, 0o077); err != nil {
		return 0, "", false, err
	}
	blob, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	_, raw, err := Open(key, PurposeCreds, blob)
	if err != nil {
		return 0, "", false, err
	}
	var c creds
	if err := json.Unmarshal(raw, &c); err != nil {
		return 0, "", false, ErrDecrypt
	}
	return c.APIID, c.APIHash, true, nil
}

// UserID is the bound account id (0 before the first Commit).
func (s *Store) UserID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uid
}

// LoadSession implements session.Storage.
func (s *Store) LoadSession(context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) == 0 {
		return nil, session.ErrNotFound
	}
	return append([]byte(nil), s.data...), nil
}

// StoreSession implements session.Storage.
func (s *Store) StoreSession(_ context.Context, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append([]byte(nil), data...)
	if s.uid == 0 {
		return nil // not logged in yet: memory only
	}
	return s.persistLocked()
}

// Commit binds the session to the account id and writes it to disk.
func (s *Store) Commit(uid int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if uid == 0 {
		return errors.New("refusing to bind session to user id 0")
	}
	s.uid = uid
	return s.persistLocked()
}

func (s *Store) persistLocked() error {
	blob, err := Seal(s.key, PurposeSession, s.uid, s.data)
	if err != nil {
		return err
	}
	return home.WriteAtomic(s.h.Path(sessionFile), blob, 0o600)
}
