package link

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/secretbox"
)

// PGStore is the Store on the bot_links table (schema.sql). The pool must be
// opened as the instance (pgstore.Open): nothing here filters on it.
type PGStore struct {
	pool *pgxpool.Pool
	box  *secretbox.Box
}

// NewPGStore keeps pairings in pool, sealing keys with box. A box without a
// key refuses every write that would store one.
func NewPGStore(pool *pgxpool.Pool, box *secretbox.Box) *PGStore {
	return &PGStore{pool: pool, box: box}
}

const pairCols = `address, product, role, username, label, key_id, next_key_id is not null,
	connected_at, last_seen_at, last_error`

type scanner interface{ Scan(dest ...any) error }

func scanPair(r scanner, extra ...any) (Pair, error) {
	var p Pair
	var role string
	var keyID int32
	dest := append([]any{&p.Address, &p.Product, &role, &p.Username, &p.Label, &keyID, &p.Rotating,
		&p.ConnectedAt, &p.LastSeenAt, &p.LastError}, extra...)
	if err := r.Scan(dest...); err != nil {
		return Pair{}, err
	}
	p.Role, p.KeyID = Role(role), keyIDOf(keyID)
	return p, nil
}

func aad(address string, keyID uint16) string { return fmt.Sprintf("link/%s/%d", address, keyID) }

func (s *PGStore) seal(address string, keyID uint16, k linkv1.Key) ([]byte, error) {
	return s.box.Seal(linkv1.EncodeKey(k), aad(address, keyID))
}

func (s *PGStore) open(address string, keyID uint16, sealed []byte) (linkv1.Key, error) {
	plain, err := s.box.Open(sealed, aad(address, keyID))
	if err != nil {
		return linkv1.Key{}, fmt.Errorf("link: opening the key of %s: %w", address, err)
	}
	return linkv1.ParseKey(plain)
}

// List implements Store.
func (s *PGStore) List(ctx context.Context) ([]Pair, error) {
	rows, err := s.pool.Query(ctx, `select `+pairCols+` from bot_links order by created_at, address`)
	if err != nil {
		return nil, pgstore.Wrap("list links", err)
	}
	defer rows.Close()
	out := []Pair{}
	for rows.Next() {
		p, err := scanPair(rows)
		if err != nil {
			return nil, pgstore.Wrap("list links", err)
		}
		out = append(out, p)
	}
	return out, pgstore.Wrap("list links", rows.Err())
}

// Get implements Store.
func (s *PGStore) Get(ctx context.Context, address string) (Pair, error) {
	p, err := scanPair(s.pool.QueryRow(ctx, `select `+pairCols+` from bot_links where address = $1`, address))
	return p, pgstore.Wrap("get link", err)
}

// keyIDOf reads a key id column; the table's check keeps it in range.
func keyIDOf(n int32) uint16 {
	if n < 0 || n > math.MaxUint16 {
		return 0
	}
	return uint16(n)
}

// newKeyID is the id after current; 0 is never issued, so the count wraps to 1.
func newKeyID(current uint16) uint16 {
	if next := current + 1; next != 0 {
		return next
	}
	return 1
}

// Create implements Store.
func (s *PGStore) Create(ctx context.Context, p NewPair) (Pair, Issued, error) {
	in, err := newIssued(1)
	if err != nil {
		return Pair{}, Issued{}, err
	}
	sealed, err := s.seal(p.Address, in.KeyID, in.Key)
	if err != nil {
		return Pair{}, Issued{}, err
	}
	got, err := scanPair(s.pool.QueryRow(ctx, `insert into bot_links (address, product, role, username, label, key_id, key_sealed)
		values ($1, $2, 'provider', $3, $4, $5, $6) returning `+pairCols, p.Address, p.Product, p.Username, p.Label, int32(in.KeyID), sealed))
	if err != nil {
		return Pair{}, Issued{}, pgstore.Wrap("create link", err)
	}
	return got, in, nil
}

func newIssued(keyID uint16) (Issued, error) {
	k, err := linkv1.NewKey()
	return Issued{KeyID: keyID, Key: k}, err
}

// Put implements Store.
func (s *PGStore) Put(ctx context.Context, p NewPair, in Issued) (Pair, error) {
	sealed, err := s.seal(p.Address, in.KeyID, in.Key)
	if err != nil {
		return Pair{}, err
	}
	got, err := scanPair(s.pool.QueryRow(ctx, `insert into bot_links (address, product, role, username, label, key_id, key_sealed, connected_at)
		values ($1, $2, 'consumer', $3, $4, $5, $6, now())
		on conflict (instance_id, address) do update set product = excluded.product, role = 'consumer',
			username = excluded.username, label = excluded.label, key_id = excluded.key_id,
			key_sealed = excluded.key_sealed, next_key_id = null, next_key_sealed = null,
			connected_at = now(), rotated_at = now(), last_error = ''
		returning `+pairCols, p.Address, p.Product, p.Username, p.Label, int32(in.KeyID), sealed))
	return got, pgstore.Wrap("put link", err)
}

// Confirm implements Store.
func (s *PGStore) Confirm(ctx context.Context, address string) (Pair, error) {
	got, err := scanPair(s.pool.QueryRow(ctx, `update bot_links set
			key_id = coalesce(next_key_id, key_id), key_sealed = coalesce(next_key_sealed, key_sealed),
			rotated_at = case when next_key_id is not null then now() else rotated_at end,
			next_key_id = null, next_key_sealed = null, connected_at = now(), last_error = ''
		where address = $1 returning `+pairCols, address))
	return got, pgstore.Wrap("confirm link", err)
}

// Rotate implements Store.
func (s *PGStore) Rotate(ctx context.Context, address string) (Pair, Issued, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Pair{}, Issued{}, pgstore.Wrap("rotate link", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var cur, next *int32
	if err := tx.QueryRow(ctx, `select key_id, next_key_id from bot_links where address = $1 for update`, address).Scan(&cur, &next); err != nil {
		return Pair{}, Issued{}, pgstore.Wrap("rotate link", err)
	}
	base := keyIDOf(*cur)
	if next != nil {
		base = keyIDOf(*next) // a rotation nobody confirmed is replaced, never stacked
	}
	in, err := newIssued(newKeyID(base))
	if err != nil {
		return Pair{}, Issued{}, err
	}
	sealed, err := s.seal(address, in.KeyID, in.Key)
	if err != nil {
		return Pair{}, Issued{}, err
	}
	got, err := scanPair(tx.QueryRow(ctx, `update bot_links set next_key_id = $2, next_key_sealed = $3
		where address = $1 returning `+pairCols, address, int32(in.KeyID), sealed))
	if err != nil {
		return Pair{}, Issued{}, pgstore.Wrap("rotate link", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Pair{}, Issued{}, pgstore.Wrap("rotate link", err)
	}
	return got, in, nil
}

// Delete implements Store.
func (s *PGStore) Delete(ctx context.Context, address string) error {
	tag, err := s.pool.Exec(ctx, `delete from bot_links where address = $1`, address)
	if err != nil {
		return pgstore.Wrap("delete link", err)
	}
	if tag.RowsAffected() == 0 {
		return pgstore.Wrap("delete link", pgx.ErrNoRows)
	}
	return nil
}

// Key implements Store.
func (s *PGStore) Key(ctx context.Context, address string, keyID uint16) (Pair, linkv1.Key, error) {
	var nextID *int32
	var cur, next []byte
	p, err := scanPair(s.pool.QueryRow(ctx, `select `+pairCols+`, next_key_id, key_sealed, next_key_sealed
		from bot_links where address = $1`, address), &nextID, &cur, &next)
	if err != nil {
		return Pair{}, linkv1.Key{}, pgstore.Wrap("link key", err)
	}
	switch {
	case p.KeyID == keyID:
		k, err := s.open(address, keyID, cur)
		return p, k, err
	case nextID != nil && keyIDOf(*nextID) == keyID:
		k, err := s.open(address, keyID, next)
		return p, k, err
	}
	return Pair{}, linkv1.Key{}, fmt.Errorf("link key: %w", pgstore.ErrNotFound)
}

// Signing implements Store.
func (s *PGStore) Signing(ctx context.Context, address string) (Pair, linkv1.Key, error) {
	var sealed []byte
	p, err := scanPair(s.pool.QueryRow(ctx, `select `+pairCols+`, key_sealed from bot_links where address = $1`, address), &sealed)
	if err != nil {
		return Pair{}, linkv1.Key{}, pgstore.Wrap("link key", err)
	}
	k, err := s.open(address, p.KeyID, sealed)
	return p, k, err
}

// Touch implements Store.
func (s *PGStore) Touch(ctx context.Context, address, username string, at time.Time, errText string) error {
	var seen *time.Time
	if !at.IsZero() {
		seen = &at
	}
	if len(errText) > linkv1.MaxCode {
		errText = errText[:linkv1.MaxCode]
	}
	_, err := s.pool.Exec(ctx, `update bot_links set
			username = coalesce(nullif($2, ''), username),
			last_seen_at = coalesce($3::timestamptz, last_seen_at),
			last_error = $4
		where address = $1 and (
			($2 <> '' and username <> $2) or last_error <> $4
			or ($3::timestamptz is not null and (last_seen_at is null or last_seen_at < $3::timestamptz - interval '1 minute')))`,
		address, username, seen, errText)
	return pgstore.Wrap("touch link", err)
}

var _ Store = (*PGStore)(nil)

// isNotFound is how the rest of the package asks "no such pairing".
func isNotFound(err error) bool { return errors.Is(err, pgstore.ErrNotFound) }
