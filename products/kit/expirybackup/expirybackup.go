// Package expirybackup is the one shared expiry-backup / renewal-restore
// contract for every bot (LAW-BACKUP-02, owner 2026-12-31). No bot
// duplicates this logic; a bot supplies only its snapshot/restore seam.
//
// Owner rule: if a customer forgets to renew and the free tier is full or
// the service stops, back up that instance's database and everything
// belonging to the customer, store it safely, and on charge/renewal
// restore it automatically so no customer data is lost.
//
// Guarantees enforced here, once, for all bots:
//   - Trigger is the dynamic entitlement plan flip (kit/plantype):
//     paid -> free backs up, free -> paid restores. No restart involved.
//   - The backup is encrypted (kit/secretbox AES-256-GCM, no plaintext
//     fallback) and instance-scoped: manifest instance_id plus AAD
//     binding, so another instance's backup never opens or restores.
//   - Verified before stop/delete: the stored backup is read back,
//     decrypted and hash-checked; GuardStop refuses until that passes.
//     A failed backup therefore never lets the service stop or delete.
//   - Restore is idempotent by backup id: a repeated renewal restores
//     nothing twice, so money inside a backup never doubles. The bot's
//     restore seam must also honour RestoreMeta.IdempotencyKey and put
//     money only into an instance with no wallet money yet.
//   - A corrupt backup is refused whole and kept, never half-restored.
//   - Retention is an owner decision, still open: RetentionDays == 0
//     (the placeholder) never auto-deletes a customer backup.
package expirybackup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/secretbox"
)

// Plan values are the canonical entitlement values (kit/plantype).
const (
	PlanFree = "free"
	PlanPaid = "paid"
)

// ReasonExpiry is the backup reason for a forgotten-renewal stop.
const ReasonExpiry = "expiry"

var (
	// ErrNoVerifiedBackup: stop/delete was asked before a verified
	// expiry backup exists. The service must keep running / keep data.
	ErrNoVerifiedBackup = errors.New("expirybackup: no verified expiry backup, stop/delete refused")
	// ErrCorrupt: stored backup failed decrypt or hash verification.
	ErrCorrupt = errors.New("expirybackup: backup is corrupt, refused and kept")
	// ErrCrossInstance: backup belongs to another instance or bot.
	ErrCrossInstance = errors.New("expirybackup: backup belongs to another instance")
	// ErrNotImplemented is returned by a bot seam whose store-level
	// snapshot export is not built yet (stated, never silent).
	ErrNotImplemented = errors.New("expirybackup: bot snapshot seam not implemented yet")
)

// Snapshotter is the bot's half: a complete snapshot of everything
// belonging to the customer in this instance (database rows, settings,
// users, balances/ledger where the bot holds money). No secrets or
// credentials travel in a snapshot (LAW-BACKUP-01).
type Snapshotter interface {
	Snapshot(ctx context.Context) ([]byte, error)
}

// RestoreMeta tells the bot seam what it is restoring.
type RestoreMeta struct {
	BackupID string
	// IdempotencyKey equals BackupID: applying the same key twice must
	// change nothing the second time, money included.
	IdempotencyKey string
	InstanceID     string
	Bot            string
	CreatedAt      time.Time
}

// Restorer is the bot's half on renewal. It must be idempotent by
// RestoreMeta.IdempotencyKey and restore money only into an instance
// with no wallet money yet, so a replay can never double a balance.
type Restorer interface {
	RestoreSnapshot(ctx context.Context, data []byte, meta RestoreMeta) error
}

// Bot is the full seam a bot supplies; everything else is shared here.
type Bot interface {
	Snapshotter
	Restorer
}

// Manifest describes one stored expiry backup. It never contains data.
type Manifest struct {
	ID            string     `json:"id"`
	InstanceID    string     `json:"instance_id"`
	Bot           string     `json:"bot"`
	Reason        string     `json:"reason"`
	FormatVersion int        `json:"format_version"`
	CreatedAt     time.Time  `json:"created_at"`
	SHA256        string     `json:"sha256"` // of the plaintext snapshot
	Size          int        `json:"size"`   // plaintext bytes
	Verified      bool       `json:"verified"`
	RestoredAt    *time.Time `json:"restored_at,omitempty"`
	// RetentionUntil is nil while the owner retention decision is open;
	// nil means never auto-delete.
	RetentionUntil *time.Time `json:"retention_until,omitempty"`
}

// Record is a manifest plus its encrypted snapshot.
type Record struct {
	Manifest   Manifest
	Ciphertext []byte
}

// Store is where expiry backups live (production: platform backup
// storage service; tests/local: MemStore). Implementations must scope
// every read by instance_id + bot (LAW-TENANT-01).
type Store interface {
	Put(ctx context.Context, rec Record) error
	Get(ctx context.Context, instanceID, bot, id string) (Record, error)
	Latest(ctx context.Context, instanceID, bot string) (Record, error)
	// List returns all backups for the instance+bot, newest first.
	List(ctx context.Context, instanceID, bot string) ([]Record, error)
	Delete(ctx context.Context, instanceID, bot, id string) error
	MarkRestored(ctx context.Context, instanceID, bot, id string, at time.Time) error
}

// ErrNotFound is returned by Store when no backup matches.
var ErrNotFound = errors.New("expirybackup: no backup found")

// MemStore is the local/test Store. It deep-copies on the way in and out
// so a caller cannot mutate a stored backup.
type MemStore struct {
	mu   sync.Mutex
	byID map[string]Record
}

func NewMemStore() *MemStore { return &MemStore{byID: map[string]Record{}} }

func cloneRecord(r Record) Record {
	r.Ciphertext = append([]byte(nil), r.Ciphertext...)
	if r.Manifest.RestoredAt != nil {
		at := *r.Manifest.RestoredAt
		r.Manifest.RestoredAt = &at
	}
	if r.Manifest.RetentionUntil != nil {
		at := *r.Manifest.RetentionUntil
		r.Manifest.RetentionUntil = &at
	}
	return r
}

func (s *MemStore) Put(_ context.Context, rec Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.byID[rec.Manifest.ID]; ok {
		// Only the verified-flag update of the identical record may
		// overwrite; anything else would reset RestoredAt / swap data.
		if old.Manifest.SHA256 != rec.Manifest.SHA256 ||
			old.Manifest.InstanceID != rec.Manifest.InstanceID ||
			(old.Manifest.RestoredAt != nil && rec.Manifest.RestoredAt == nil) {
			return errors.New("expirybackup: backup id already exists")
		}
	}
	s.byID[rec.Manifest.ID] = cloneRecord(rec)
	return nil
}

func (s *MemStore) Get(_ context.Context, instanceID, bot, id string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok || rec.Manifest.InstanceID != instanceID || rec.Manifest.Bot != bot {
		return Record{}, ErrNotFound
	}
	return cloneRecord(rec), nil
}

func (s *MemStore) List(_ context.Context, instanceID, bot string) ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for _, rec := range s.byID {
		if rec.Manifest.InstanceID == instanceID && rec.Manifest.Bot == bot {
			out = append(out, cloneRecord(rec))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Manifest, out[j].Manifest
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID > b.ID
	})
	return out, nil
}

func (s *MemStore) Delete(_ context.Context, instanceID, bot, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok || rec.Manifest.InstanceID != instanceID || rec.Manifest.Bot != bot {
		return ErrNotFound
	}
	delete(s.byID, id)
	return nil
}

func (s *MemStore) Latest(_ context.Context, instanceID, bot string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Record
	for _, rec := range s.byID {
		if rec.Manifest.InstanceID != instanceID || rec.Manifest.Bot != bot {
			continue
		}
		if best == nil || rec.Manifest.CreatedAt.After(best.Manifest.CreatedAt) ||
			(rec.Manifest.CreatedAt.Equal(best.Manifest.CreatedAt) && rec.Manifest.ID > best.Manifest.ID) {
			cp := cloneRecord(rec)
			best = &cp
		}
	}
	if best == nil {
		return Record{}, ErrNotFound
	}
	return *best, nil
}

func (s *MemStore) MarkRestored(_ context.Context, instanceID, bot, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok || rec.Manifest.InstanceID != instanceID || rec.Manifest.Bot != bot {
		return ErrNotFound
	}
	if rec.Manifest.RestoredAt == nil {
		rec.Manifest.RestoredAt = &at
		s.byID[id] = rec
	}
	return nil
}

// Engine runs the law for one instance of one bot.
type Engine struct {
	InstanceID string
	Bot        string
	Source     Bot
	Store      Store
	Box        *secretbox.Box // nil/keyless: backup refused, never plaintext
	// RetentionDays is the owner retention decision. 0 = decision open,
	// never auto-delete (placeholder until the owner sets it).
	RetentionDays int
	Now           func() time.Time
	// Report is the daftar seam (LAW-DAFTAR-01): backup, restore and
	// every refusal are reported. Nil is allowed locally.
	Report func(event string, m Manifest)

	// MaxSnapshotBytes caps the in-memory snapshot; 0 = 256 MiB.
	// A larger snapshot is refused (and stop stays refused) rather
	// than OOM-killing the bot; streaming is future work.
	MaxSnapshotBytes int

	mu             sync.Mutex
	opMu           sync.Mutex // serialises backup/restore on this engine
	lastPlan       string     // "" until seeded/observed
	pendingBackup  bool       // expiry seen, backup not yet verified
	pendingRestore bool       // renewal seen, restore not yet done
	// episodeStart bounds restore: backups from before the last expiry
	// episode are stale and must never roll back live data.
	episodeStart time.Time
	verifiedID   string // backup verified in this expiry episode
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) report(event string, m Manifest) {
	if e.Report != nil {
		e.Report(event, m)
	}
}

// aad binds the manifest metadata into the ciphertext: tampering with
// created_at/sha256/size/reason in the store breaks decryption, so a
// rollback to an old backup or a swapped hash cannot pass silently.
func aad(m Manifest) string {
	return "expirybackup/v1\n" + m.InstanceID + "\n" + m.Bot + "\n" + m.ID +
		"\n" + m.Reason + "\n" + strconv.FormatInt(m.CreatedAt.Unix(), 10) +
		"\n" + m.SHA256 + "\n" + strconv.Itoa(m.Size)
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SeedLastPlan records the plan known before this process started (from
// the stored entitlement/daftar), so an expiry that happened while the
// bot was down still triggers the backup on the first free observation.
func (e *Engine) SeedLastPlan(plan string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastPlan = plan
}

// HandlePlan is wired to the dynamic entitlement flip
// (plantype.Resolver.OnChange via WirePlan, plus its reconcile loop).
// paid -> free takes the expiry backup; free -> paid restores it.
// lastPlan always advances on a flip; pending flags carry the retry,
// so a failed backup/restore is retried by the next observation of the
// same plan, and an expiry after a failed restore still backs up.
// It returns what it did: "backup", "restore", or "" for no action.
func (e *Engine) HandlePlan(ctx context.Context, plan string) (string, error) {
	e.mu.Lock()
	prev := e.lastPlan
	if prev == PlanPaid && plan == PlanFree {
		e.pendingBackup = true
		e.pendingRestore = false
		e.episodeStart = e.now().UTC()
	}
	if prev == PlanFree && plan == PlanPaid {
		e.pendingRestore = true
		// pendingBackup may still be true: this expiry's backup never
		// verified and the service never stopped, so live data is
		// authoritative and older backups are stale (episodeStart
		// makes RestoreOnRenewal supersede, never restore, them).
		e.pendingBackup = false
	}
	e.lastPlan = plan
	pendingBackup, pendingRestore := e.pendingBackup, e.pendingRestore
	e.mu.Unlock()

	switch {
	case plan == PlanFree && pendingBackup:
		if _, err := e.BackupOnExpiry(ctx); err != nil {
			return "", err // pendingBackup stays: reconcile retries
		}
		e.mu.Lock()
		e.pendingBackup = false
		e.mu.Unlock()
		return "backup", nil
	case plan == PlanPaid && pendingRestore:
		restored, err := e.RestoreOnRenewal(ctx)
		if err != nil {
			return "", err // pendingRestore stays: reconcile retries
		}
		e.mu.Lock()
		e.pendingRestore = false
		e.mu.Unlock()
		if restored {
			return "restore", nil
		}
	}
	return "", nil
}

// BackupOnExpiry snapshots, encrypts, stores and verifies by read-back.
// Only a verified backup lets GuardStop pass.
func (e *Engine) BackupOnExpiry(ctx context.Context) (Manifest, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	// A new expiry episode invalidates any older verified backup: stop
	// must be earned by a backup of the current data, not a stale one.
	e.mu.Lock()
	e.verifiedID = ""
	e.mu.Unlock()
	if e.InstanceID == "" || e.Bot == "" || e.Source == nil || e.Store == nil {
		return Manifest{}, errors.New("expirybackup: engine not wired")
	}
	if !e.Box.Available() {
		m := Manifest{InstanceID: e.InstanceID, Bot: e.Bot, Reason: ReasonExpiry}
		e.report("expiry_backup.refused_no_key", m)
		return Manifest{}, secretbox.ErrNoKey
	}
	data, err := e.Source.Snapshot(ctx)
	if err != nil {
		e.report("expiry_backup.failed", Manifest{InstanceID: e.InstanceID, Bot: e.Bot, Reason: ReasonExpiry})
		return Manifest{}, fmt.Errorf("expirybackup: snapshot: %w", err)
	}
	maxBytes := e.MaxSnapshotBytes
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	if len(data) > maxBytes {
		e.report("expiry_backup.too_large", Manifest{InstanceID: e.InstanceID, Bot: e.Bot, Reason: ReasonExpiry})
		return Manifest{}, fmt.Errorf("expirybackup: snapshot %d bytes over cap %d", len(data), maxBytes)
	}
	id, err := newID()
	if err != nil {
		return Manifest{}, err
	}
	sum := sha256.Sum256(data)
	m := Manifest{
		ID: id, InstanceID: e.InstanceID, Bot: e.Bot, Reason: ReasonExpiry,
		FormatVersion: 1, CreatedAt: e.now().UTC(),
		SHA256: hex.EncodeToString(sum[:]), Size: len(data),
	}
	if e.RetentionDays > 0 {
		until := m.CreatedAt.AddDate(0, 0, e.RetentionDays)
		m.RetentionUntil = &until
	}
	ct, err := e.Box.Seal(string(data), aad(m))
	if err != nil {
		return Manifest{}, fmt.Errorf("expirybackup: seal: %w", err)
	}
	if err := e.Store.Put(ctx, Record{Manifest: m, Ciphertext: ct}); err != nil {
		e.report("expiry_backup.failed", m)
		return Manifest{}, fmt.Errorf("expirybackup: store: %w", err)
	}
	// Verify what was actually stored, not what we meant to store.
	stored, err := e.Store.Get(ctx, e.InstanceID, e.Bot, id)
	if err != nil {
		e.report("expiry_backup.unverified", m)
		return Manifest{}, fmt.Errorf("expirybackup: read-back: %w", err)
	}
	if _, err := e.open(stored); err != nil {
		e.report("expiry_backup.unverified", m)
		return Manifest{}, err
	}
	m.Verified = true
	// Persist Verified so panel/Creator readers see the truth.
	if err := e.Store.Put(ctx, Record{Manifest: m, Ciphertext: ct}); err != nil {
		e.report("expiry_backup.unverified", m)
		return Manifest{}, fmt.Errorf("expirybackup: persist verified: %w", err)
	}
	e.mu.Lock()
	e.verifiedID = id
	e.mu.Unlock()
	e.report("expiry_backup.verified", m)
	return m, nil
}

// open decrypts and hash-checks a stored record for this instance+bot.
func (e *Engine) open(rec Record) ([]byte, error) {
	m := rec.Manifest
	if m.InstanceID != e.InstanceID || m.Bot != e.Bot {
		return nil, ErrCrossInstance
	}
	pt, err := e.Box.Open(rec.Ciphertext, aad(m))
	if err != nil {
		return nil, ErrCorrupt
	}
	data := []byte(pt)
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != m.SHA256 || len(data) != m.Size {
		return nil, ErrCorrupt
	}
	return data, nil
}

// RestoreCapable is implemented by a bot seam that can actually restore.
// A seam without it (restore not built yet) may back up, but GuardStop
// refuses stop/delete: data is kept until restore exists.
type RestoreCapable interface{ RestoreCapable() bool }

// GuardStop must pass before the instance may stop or any customer data
// may be deleted after expiry. No verified backup, no stop/delete. It
// re-reads and re-verifies the stored record, so a stale in-memory flag
// or a vanished/corrupted record never authorises a stop.
func (e *Engine) GuardStop(ctx context.Context) error {
	if rc, ok := e.Source.(RestoreCapable); ok && !rc.RestoreCapable() {
		return ErrNotImplemented
	}
	e.mu.Lock()
	id := e.verifiedID
	e.mu.Unlock()
	if id == "" || e.Store == nil {
		return ErrNoVerifiedBackup
	}
	rec, err := e.Store.Get(ctx, e.InstanceID, e.Bot, id)
	if err != nil {
		return ErrNoVerifiedBackup
	}
	if !rec.Manifest.Verified || rec.Manifest.Reason != ReasonExpiry {
		return ErrNoVerifiedBackup
	}
	if _, err := e.open(rec); err != nil {
		return err
	}
	return nil
}

// PurgeExpired deletes backups past RetentionUntil. With the owner
// retention decision open (RetentionDays == 0, RetentionUntil nil) it
// deletes nothing, ever.
func (e *Engine) PurgeExpired(ctx context.Context) (int, error) {
	if e.RetentionDays <= 0 || e.Store == nil {
		return 0, nil
	}
	recs, err := e.Store.List(ctx, e.InstanceID, e.Bot)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		if rec.Manifest.RetentionUntil != nil && e.now().After(*rec.Manifest.RetentionUntil) {
			if err := e.Store.Delete(ctx, e.InstanceID, e.Bot, rec.Manifest.ID); err == nil {
				n++
				e.report("expiry_backup.purged", rec.Manifest)
			}
		}
	}
	return n, nil
}

// RestoreOnRenewal restores the latest expiry backup once. No backup or
// an already-restored backup is a clean no-op (false, nil), so repeated
// renewals never restore twice and money never doubles.
func (e *Engine) RestoreOnRenewal(ctx context.Context) (bool, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if e.InstanceID == "" || e.Bot == "" || e.Source == nil || e.Store == nil {
		return false, errors.New("expirybackup: engine not wired")
	}
	recs, err := e.Store.List(ctx, e.InstanceID, e.Bot)
	if err != nil {
		return false, fmt.Errorf("expirybackup: list: %w", err)
	}
	var lastErr error
	e.mu.Lock()
	episodeStart := e.episodeStart
	e.mu.Unlock()
	for _, rec := range recs { // newest first
		m := rec.Manifest
		if m.RestoredAt != nil || m.Reason != ReasonExpiry {
			continue
		}
		if !episodeStart.IsZero() && m.CreatedAt.Before(episodeStart) {
			// Stale backup from an earlier episode: supersede it,
			// never roll live data back to it.
			if err := e.Store.MarkRestored(ctx, e.InstanceID, e.Bot, m.ID, e.now().UTC()); err != nil {
				return false, fmt.Errorf("expirybackup: supersede stale: %w", err)
			}
			e.report("expiry_backup.superseded_stale", m)
			continue
		}
		if !m.Verified {
			lastErr = ErrCorrupt
			continue
		}
		data, err := e.open(rec)
		if err != nil {
			// Corrupt newest must not lock restore forever: report,
			// keep it, and fall back to the next older verified backup.
			e.report("expiry_restore.refused", m)
			lastErr = err
			continue
		}
		meta := RestoreMeta{
			BackupID: m.ID, IdempotencyKey: m.ID,
			InstanceID: e.InstanceID, Bot: e.Bot, CreatedAt: m.CreatedAt,
		}
		if err := e.Source.RestoreSnapshot(ctx, data, meta); err != nil {
			e.report("expiry_restore.failed", m)
			return false, fmt.Errorf("expirybackup: restore: %w", err)
		}
		// If marking fails, the idempotency key makes the retry a no-op
		// in the bot seam; surface the error instead of claiming success.
		if err := e.Store.MarkRestored(ctx, e.InstanceID, e.Bot, m.ID, e.now().UTC()); err != nil {
			return true, fmt.Errorf("expirybackup: mark restored: %w", err)
		}
		// Supersede every other unrestored expiry backup: an older
		// leftover (or the corrupt newest we fell back from) must never
		// resurrect stale data on a later renewal.
		for _, other := range recs {
			if other.Manifest.ID != m.ID && other.Manifest.RestoredAt == nil &&
				other.Manifest.Reason == ReasonExpiry {
				if err := e.Store.MarkRestored(ctx, e.InstanceID, e.Bot, other.Manifest.ID, e.now().UTC()); err != nil {
					return true, fmt.Errorf("expirybackup: supersede %s: %w", other.Manifest.ID, err)
				}
				e.report("expiry_backup.superseded", other.Manifest)
			}
		}
		e.mu.Lock()
		e.verifiedID = ""
		e.mu.Unlock()
		e.report("expiry_restore.done", m)
		return true, nil
	}
	if lastErr != nil {
		return false, lastErr
	}
	return false, nil
}
