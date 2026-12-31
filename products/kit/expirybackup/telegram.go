package expirybackup

// Telegram backup-file delivery (LAW-BACKUP-02 amendment, owner
// 2026-12-31): the encrypted backup file is sent inside Telegram itself
// to the configured owner/admin chat or channel, with its hash in the
// caption under the file. With that file + hash, any bot instance, a
// whole bot, or even the platform can be restored at any time. Restore
// verifies file hash, Ed25519 signature and exact scope before touching
// data; tampered or wrong-scope files are refused whole. No plaintext
// ever travels: the snapshot is secretbox-encrypted first.

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mrjvadi/products/kit/secretbox"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ScopeInstance = "instance"
	ScopeBot      = "bot"
	ScopePlatform = "platform"

	telegramFileVersion = 1
	telegramMagic       = "TGBK1\n"
	maxHeaderBytes      = 64 << 10
	// Telegram Bot API sendDocument limit for bots.
	MaxTelegramFileBytes = 50 << 20
)

var (
	ErrHashMismatch  = errors.New("expirybackup: backup file hash does not match caption hash")
	ErrBadSignature  = errors.New("expirybackup: backup file signature invalid")
	ErrWrongScope    = errors.New("expirybackup: backup scope does not match restore target")
	ErrBadBackupFile = errors.New("expirybackup: not a telegram backup file")
)

// Scope says what a backup file may restore. Instance scope needs both
// ids, bot scope only Bot, platform scope neither (whole platform).
type Scope struct {
	Kind       string `json:"kind"`
	InstanceID string `json:"instance_id,omitempty"`
	Bot        string `json:"bot,omitempty"`
}

func validID(v string) bool {
	if v == "" || len(v) > 128 {
		return false
	}
	for _, r := range v {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

func (s Scope) validate() error {
	if (s.InstanceID != "" && !validID(s.InstanceID)) || (s.Bot != "" && !validID(s.Bot)) {
		return fmt.Errorf("%w: scope id charset", ErrWrongScope)
	}
	switch s.Kind {
	case ScopeInstance:
		if s.InstanceID == "" || s.Bot == "" {
			return fmt.Errorf("%w: instance scope needs instance_id and bot", ErrWrongScope)
		}
	case ScopeBot:
		if s.Bot == "" || s.InstanceID != "" {
			return fmt.Errorf("%w: bot scope needs bot only", ErrWrongScope)
		}
	case ScopePlatform:
		if s.Bot != "" || s.InstanceID != "" {
			return fmt.Errorf("%w: platform scope takes no bot/instance", ErrWrongScope)
		}
	default:
		return fmt.Errorf("%w: unknown scope %q", ErrWrongScope, s.Kind)
	}
	return nil
}

func (s Scope) aad() string {
	b, _ := json.Marshal(s)
	return "tgbackup/v1:" + string(b)
}

// DocumentSender is the Telegram seam (production: Bot API
// sendDocument; tests: fake). Destination is the configured
// owner/admin chat or channel id.
type DocumentSender interface {
	SendDocument(ctx context.Context, chatID, filename string, data []byte, caption string) error
}

// AppliedStore durably records restored backup ids so replay after
// restart/replica cannot restore twice. Production wires a DB store
// with unique(backup_id) in the restore transaction; FileAppliedStore
// is the local durable implementation.
type AppliedStore interface {
	// ClaimApplied atomically claims backupID before restore:
	// claimed=false means already applied/claimed, do not restore.
	// Production: INSERT unique(backup_id) in the restore transaction.
	ClaimApplied(backupID string) (claimed bool, err error)
	// ReleaseApplied rolls back a claim after a failed restore.
	ReleaseApplied(backupID string) error
}

type FileAppliedStore struct {
	Path string
	mu   sync.Mutex
}

func (f *FileAppliedStore) load() (map[string]bool, error) {
	m := map[string]bool{}
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// withLock serializes distinct store objects and processes on the
// same path with an OS advisory lock (flock) held for the whole
// critical section; the kernel releases it on crash, so there is no
// stale-lock recovery and no steal race.
func (f *FileAppliedStore) withLock(fn func(map[string]bool) (bool, error)) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return false, err
	}
	lock, err := os.OpenFile(f.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return false, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	m, err := f.load()
	if err != nil {
		return false, err
	}
	changed, err := fn(m)
	if err != nil || !changed {
		return changed, err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", f.Path, os.Getpid())
	fh, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := fh.Write(b); err != nil {
		fh.Close()
		return false, err
	}
	if err := fh.Sync(); err != nil {
		fh.Close()
		return false, err
	}
	if err := fh.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, f.Path); err != nil {
		return false, err
	}
	if dir, err := os.Open(filepath.Dir(f.Path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return true, nil
}

func (f *FileAppliedStore) ClaimApplied(id string) (bool, error) {
	return f.withLock(func(m map[string]bool) (bool, error) {
		if m[id] {
			return false, nil
		}
		m[id] = true
		return true, nil
	})
}

func (f *FileAppliedStore) ReleaseApplied(id string) error {
	_, err := f.withLock(func(m map[string]bool) (bool, error) {
		if !m[id] {
			return false, nil
		}
		delete(m, id)
		return true, nil
	})
	return err
}

// ScopedKeyHex derives a per-scope encryption key from a master key
// (HMAC-SHA256 KDF): an instance key cannot open bot/platform files.
func ScopedKeyHex(masterKeyHex string, scope Scope) (string, error) {
	master, err := hex.DecodeString(masterKeyHex)
	if err != nil || len(master) < 32 {
		return "", errors.New("expirybackup: master key must be 32+ bytes hex")
	}
	if err := scope.validate(); err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(scope.aad()))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

type telegramHeader struct {
	Version   int       `json:"version"`
	BackupID  string    `json:"backup_id"`
	Scope     Scope     `json:"scope"`
	CreatedAt time.Time `json:"created_at"`
	PlainSHA  string    `json:"plain_sha256"`
	CipherSHA string    `json:"cipher_sha256"`
	Signature string    `json:"signature"` // hex Ed25519 over signingBytes
}

func (h telegramHeader) signingBytes() []byte {
	cp := h
	cp.Signature = ""
	b, _ := json.Marshal(cp)
	return append([]byte("tgbackup/v1:"), b...)
}

// TelegramBackup is the shared delivery/restore contract for every bot
// and the platform. One instance per scope; bots supply only their
// snapshot/restore seam (Bot), never duplicate this logic.
type TelegramBackup struct {
	Scope  Scope
	ChatID string // configured owner/admin chat or channel
	Sender DocumentSender
	Box    interface {
		Seal(plaintext, aad string) ([]byte, error)
		Open(ct []byte, aad string) (string, error)
	}
	SignKey   ed25519.PrivateKey // signs new backup files
	VerifyKey ed25519.PublicKey  // verifies files on restore
	Now       func() time.Time
	Report    func(event string, scope Scope, backupID string)

	// Applied is the durable idempotency store. Nil falls back to
	// in-memory only (local tests); production must wire it.
	Applied AppliedStore
	// AllowInMemoryApplied explicitly opts into non-durable replay
	// protection (local tests only). Without it, nil Applied refuses.
	AllowInMemoryApplied bool

	opMu    sync.Mutex // serializes RestoreFile: concurrent replay cannot race
	mu      sync.Mutex
	applied map[string]bool
}

// NewTelegramBackup derives the per-scope encryption box from the
// master key, so wiring cannot accidentally share one box across
// scopes. Producer passes sign+verify keys; restore target passes
// verify only (RestoreFile refuses a signing key).
func NewTelegramBackup(scope Scope, chatID string, sender DocumentSender, masterKeyHex string, signKey ed25519.PrivateKey, verifyKey ed25519.PublicKey, applied AppliedStore) (*TelegramBackup, error) {
	scoped, err := ScopedKeyHex(masterKeyHex, scope)
	if err != nil {
		return nil, err
	}
	box, err := secretbox.New(scoped)
	if err != nil {
		return nil, err
	}
	return &TelegramBackup{Scope: scope, ChatID: chatID, Sender: sender, Box: box,
		SignKey: signKey, VerifyKey: verifyKey, Applied: applied}, nil
}

func (t *TelegramBackup) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (t *TelegramBackup) report(event, id string) {
	if t.Report != nil {
		t.Report(event, t.Scope, id)
	}
}

// Caption is the text under the Telegram file: hash first, then scope,
// timestamp and version, so the owner can restore from file + caption.
func Caption(fileHash string, h telegramHeader) string {
	var b strings.Builder
	fmt.Fprintf(&b, "backup sha256: %s\n", fileHash)
	fmt.Fprintf(&b, "scope: %s", h.Scope.Kind)
	if h.Scope.Bot != "" {
		fmt.Fprintf(&b, " bot=%s", h.Scope.Bot)
	}
	if h.Scope.InstanceID != "" {
		fmt.Fprintf(&b, " instance=%s", h.Scope.InstanceID)
	}
	fmt.Fprintf(&b, "\ncreated: %s\nversion: %d\nid: %s",
		h.CreatedAt.UTC().Format(time.RFC3339), h.Version, h.BackupID)
	return b.String()
}

// ParseCaptionHash extracts the sha256 from a backup caption.
func ParseCaptionHash(caption string) (string, error) {
	for _, line := range strings.Split(caption, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "backup sha256:") {
			h := strings.TrimSpace(strings.TrimPrefix(line, "backup sha256:"))
			if len(h) == 64 {
				if _, err := hex.DecodeString(h); err == nil {
					return h, nil
				}
			}
			return "", ErrHashMismatch
		}
	}
	return "", ErrHashMismatch
}

// BuildFile encrypts and signs a snapshot into a backup file and
// returns file bytes, caption and file hash. It sends nothing.
func (t *TelegramBackup) BuildFile(snapshot []byte) (file []byte, caption, fileHash string, err error) {
	file, caption, fileHash, _, err = t.BuildFileID(snapshot)
	return file, caption, fileHash, err
}

func (t *TelegramBackup) BuildFileID(snapshot []byte) (file []byte, caption, fileHash, backupID string, err error) {
	if len(snapshot) > MaxTelegramFileBytes {
		return nil, "", "", "", fmt.Errorf("expirybackup: snapshot %d bytes exceeds telegram limit", len(snapshot))
	}
	if err := t.Scope.validate(); err != nil {
		return nil, "", "", "", err
	}
	if t.Box == nil || len(t.SignKey) != ed25519.PrivateKeySize {
		return nil, "", "", "", errors.New("expirybackup: encryption/signing key not wired, backup refused")
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, "", "", "", err
	}
	ct, err := t.Box.Seal(string(snapshot), t.Scope.aad())
	if err != nil {
		return nil, "", "", "", err
	}
	plainSum := sha256.Sum256(snapshot)
	cipherSum := sha256.Sum256(ct)
	h := telegramHeader{
		Version: telegramFileVersion, BackupID: hex.EncodeToString(idBytes),
		Scope: t.Scope, CreatedAt: t.now().UTC(),
		PlainSHA: hex.EncodeToString(plainSum[:]), CipherSHA: hex.EncodeToString(cipherSum[:]),
	}
	h.Signature = hex.EncodeToString(ed25519.Sign(t.SignKey, h.signingBytes()))
	headerJSON, err := json.Marshal(h)
	if err != nil {
		return nil, "", "", "", err
	}
	file = append([]byte(telegramMagic), make([]byte, 4)...)
	binary.BigEndian.PutUint32(file[len(telegramMagic):], uint32(len(headerJSON)))
	file = append(file, headerJSON...)
	file = append(file, ct...)
	sum := sha256.Sum256(file)
	fileHash = hex.EncodeToString(sum[:])
	return file, Caption(fileHash, h), fileHash, h.BackupID, nil
}

// Deliver builds the backup file and sends it inside Telegram to the
// configured owner/admin chat/channel with the hash caption.
func (t *TelegramBackup) Deliver(ctx context.Context, snapshot []byte) (fileHash string, err error) {
	if t.Sender == nil || t.ChatID == "" {
		return "", errors.New("expirybackup: telegram destination not configured")
	}
	file, caption, hash, backupID, err := t.BuildFileID(snapshot)
	if err != nil {
		return "", err
	}
	if len(file) > MaxTelegramFileBytes {
		return "", fmt.Errorf("expirybackup: backup file %d bytes exceeds telegram limit", len(file))
	}
	// Verify before send: a key mismatch must surface now, not at
	// disaster-restore time.
	if err := t.verifyFile(file, hash); err != nil {
		t.report("telegram_backup_verify_failed", backupID)
		return "", err
	}
	name := "backup-" + t.Scope.Kind
	if t.Scope.Bot != "" {
		name += "-" + t.Scope.Bot
	}
	name += ".tgbk"
	if err := t.Sender.SendDocument(ctx, t.ChatID, name, file, caption); err != nil {
		t.report("telegram_backup_send_failed", backupID)
		return "", err
	}
	t.report("telegram_backup_sent", backupID)
	return hash, nil
}

// RestoreFile is the restore command: given the file from Telegram and
// the hash from its caption, verify hash + signature + exact scope,
// decrypt, then apply through the bot/platform restorer seam.
// Idempotent by backup id: replaying the same file changes nothing,
// money included. Tampered/wrong-scope files are refused whole.
// verifyFile checks hash, scope, signature and cipher hash without
// decrypting or restoring. Used by Deliver (verify-before-send).
func (t *TelegramBackup) verifyFile(file []byte, captionHash string) error {
	if len(file) > MaxTelegramFileBytes {
		return fmt.Errorf("expirybackup: backup file too large")
	}
	sum := sha256.Sum256(file)
	if captionHash == "" || !strings.EqualFold(hex.EncodeToString(sum[:]), captionHash) {
		return ErrHashMismatch
	}
	h, ct, err := parseTelegramFile(file)
	if err != nil {
		return err
	}
	if h.Scope != t.Scope {
		return ErrWrongScope
	}
	if len(t.VerifyKey) != ed25519.PublicKeySize {
		return errors.New("expirybackup: verify key not wired, restore refused")
	}
	sig, err := hex.DecodeString(h.Signature)
	if err != nil || !ed25519.Verify(t.VerifyKey, h.signingBytes(), sig) {
		return ErrBadSignature
	}
	cipherSum := sha256.Sum256(ct)
	if hex.EncodeToString(cipherSum[:]) != h.CipherSHA {
		return ErrCorrupt
	}
	if t.Box == nil {
		return errors.New("expirybackup: decryption key not wired")
	}
	plain, err := t.Box.Open(ct, h.Scope.aad())
	if err != nil {
		return ErrCorrupt
	}
	plainSum := sha256.Sum256([]byte(plain))
	if hex.EncodeToString(plainSum[:]) != h.PlainSHA {
		return ErrCorrupt
	}
	return nil
}

func (t *TelegramBackup) RestoreFile(ctx context.Context, file []byte, captionHash string, restorer Restorer) error {
	// Key separation: a restore target never holds the signing key.
	if len(t.SignKey) != 0 {
		return errors.New("expirybackup: restore target must not hold signing key")
	}
	if restorer == nil {
		return errors.New("expirybackup: restorer not wired")
	}
	if len(file) > MaxTelegramFileBytes {
		return fmt.Errorf("expirybackup: backup file too large")
	}
	if t.Applied == nil && !t.AllowInMemoryApplied {
		return errors.New("expirybackup: durable applied store not wired, restore refused")
	}
	t.opMu.Lock()
	defer t.opMu.Unlock()
	if err := t.Scope.validate(); err != nil {
		return err
	}
	sum := sha256.Sum256(file)
	if captionHash == "" || !strings.EqualFold(hex.EncodeToString(sum[:]), captionHash) {
		t.report("telegram_restore_refused_hash", "")
		return ErrHashMismatch
	}
	h, ct, err := parseTelegramFile(file)
	if err != nil {
		t.report("telegram_restore_refused_format", "")
		return err
	}
	if h.Scope != t.Scope {
		t.report("telegram_restore_refused_scope", h.BackupID)
		return ErrWrongScope
	}
	if len(t.VerifyKey) != ed25519.PublicKeySize {
		return errors.New("expirybackup: verify key not wired, restore refused")
	}
	sig, err := hex.DecodeString(h.Signature)
	if err != nil || !ed25519.Verify(t.VerifyKey, h.signingBytes(), sig) {
		t.report("telegram_restore_refused_signature", h.BackupID)
		return ErrBadSignature
	}
	cipherSum := sha256.Sum256(ct)
	if hex.EncodeToString(cipherSum[:]) != h.CipherSHA {
		t.report("telegram_restore_refused_tamper", h.BackupID)
		return ErrCorrupt
	}
	t.mu.Lock()
	if t.applied[h.BackupID] {
		t.mu.Unlock()
		return nil // replay: already restored, money never doubles
	}
	t.mu.Unlock()
	if t.Box == nil {
		return errors.New("expirybackup: decryption key not wired, restore refused")
	}
	plain, err := t.Box.Open(ct, h.Scope.aad())
	if err != nil {
		t.report("telegram_restore_refused_decrypt", h.BackupID)
		return ErrCorrupt
	}
	plainSum := sha256.Sum256([]byte(plain))
	if hex.EncodeToString(plainSum[:]) != h.PlainSHA {
		t.report("telegram_restore_refused_tamper", h.BackupID)
		return ErrCorrupt
	}
	// Claim only after every deterministic validation (hash, scope,
	// signature, decrypt, plain hash) passed: a wrong-key failure
	// must not burn the backup id and block the fixed-key retry.
	claimed := false
	if t.Applied != nil {
		c, err := t.Applied.ClaimApplied(h.BackupID)
		if err != nil {
			return err
		}
		if !c {
			return nil // already claimed/applied: replay, no double
		}
		claimed = true
	}
	if err := restorer.RestoreSnapshot(ctx, []byte(plain), RestoreMeta{
		BackupID: h.BackupID, IdempotencyKey: h.BackupID,
		InstanceID: h.Scope.InstanceID, Bot: h.Scope.Bot, CreatedAt: h.CreatedAt,
	}); err != nil {
		if claimed {
			if rerr := t.Applied.ReleaseApplied(h.BackupID); rerr != nil {
				return fmt.Errorf("%w (release claim failed: %v)", err, rerr)
			}
		}
		return err
	}
	t.mu.Lock()
	if t.applied == nil {
		t.applied = map[string]bool{}
	}
	t.applied[h.BackupID] = true
	t.mu.Unlock()
	t.report("telegram_restore_done", h.BackupID)
	return nil
}

func parseTelegramFile(file []byte) (telegramHeader, []byte, error) {
	var h telegramHeader
	if len(file) < len(telegramMagic)+4 || string(file[:len(telegramMagic)]) != telegramMagic {
		return h, nil, ErrBadBackupFile
	}
	n := int(binary.BigEndian.Uint32(file[len(telegramMagic):]))
	start := len(telegramMagic) + 4
	if n <= 0 || n > maxHeaderBytes || start+n > len(file) {
		return h, nil, ErrBadBackupFile
	}
	if err := json.Unmarshal(file[start:start+n], &h); err != nil {
		return h, nil, ErrBadBackupFile
	}
	if h.Version != telegramFileVersion {
		return h, nil, ErrBadBackupFile
	}
	return h, file[start+n:], nil
}
