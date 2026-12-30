package forcejoin

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/joinlink"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Schema names a product's lock table. Every table has id, chat_id, title, url,
// active and created_at; the other columns are named here, "" meaning the
// product has no such column (and the lock keeps the default).
type Schema struct {
	Table string

	Source, Position, Kind, Mode, JoinRequest, RequestURL string
	MemberCap, CapFrom, OffReason, CreatedBy, UpdatedAt   string
}

var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// Patch changes a lock; nil and false leave a field alone.
type Patch struct {
	Title       *string
	Link        *joinlink.State
	Active      *bool
	Mode        *Mode
	MemberCap   *int
	JoinRequest *bool
	RequestURL  *string
	// ResetProgress restarts the member cap's count.
	ResetProgress bool
}

// Apply is the lock the patch makes of l.
func (p Patch) Apply(l Lock) Lock {
	set(&l.Title, p.Title)
	if p.Link != nil {
		l.URL, l.Source = p.Link.URL, p.Link.Source
	}
	if p.Active != nil {
		l.Active, l.OffReason = *p.Active, OffOwner
	}
	set(&l.Mode, p.Mode)
	set(&l.MemberCap, p.MemberCap)
	set(&l.JoinRequest, p.JoinRequest)
	set(&l.RequestURL, p.RequestURL)
	return l
}

func set[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

// Store keeps the locks in the product's table. The pool carries the tenant.
type Store struct {
	pool *pgxpool.Pool
	s    Schema
	// Check runs inside a change, before it is written: a product refuses a
	// switch-on its own tables forbid. Optional.
	Check func(ctx context.Context, tx pgx.Tx, next Lock, p Patch) error
}

// NewStore refuses a name that is not a plain identifier: names go into SQL.
func NewStore(pool *pgxpool.Pool, s Schema) (*Store, error) {
	for _, n := range []string{s.Table, s.Source, s.Position, s.Kind, s.Mode, s.JoinRequest, s.RequestURL,
		s.MemberCap, s.CapFrom, s.OffReason, s.CreatedBy, s.UpdatedAt} {
		if n != "" && !identifier.MatchString(n) {
			return nil, fmt.Errorf("forcejoin: %q is not a column or table name", n)
		}
	}
	if pool == nil || s.Table == "" {
		return nil, errors.New("forcejoin: a pool and a table are required")
	}
	return &Store{pool: pool, s: s}, nil
}

// column is one optional column: how it is read, and written.
type column struct {
	name, read string
	scan       func(*Lock) any
	value      func(Lock) any
}

func (s *Store) columns() []column {
	n := s.s
	all := []column{
		{"chat_id", "coalesce(chat_id, 0)", func(l *Lock) any { return &l.ChatID }, func(l Lock) any { return nullZero(l.ChatID) }},
		{"title", "title", func(l *Lock) any { return &l.Title }, func(l Lock) any { return l.Title }},
		{"url", "url", func(l *Lock) any { return &l.URL }, func(l Lock) any { return l.URL }},
		{"active", "active", func(l *Lock) any { return &l.Active }, func(l Lock) any { return l.Active }},
		{n.Source, n.Source, func(l *Lock) any { return &l.Source }, func(l Lock) any { return l.Source }},
		{n.Kind, n.Kind, func(l *Lock) any { return &l.Kind }, func(l Lock) any { return l.Kind }},
		{n.Mode, n.Mode, func(l *Lock) any { return &l.Mode }, func(l Lock) any { return l.Mode }},
		{n.JoinRequest, n.JoinRequest, func(l *Lock) any { return &l.JoinRequest }, func(l Lock) any { return l.JoinRequest }},
		{n.RequestURL, n.RequestURL, func(l *Lock) any { return &l.RequestURL }, func(l Lock) any { return l.RequestURL }},
		{n.MemberCap, "coalesce(" + n.MemberCap + ", 0)", func(l *Lock) any { return &l.MemberCap }, func(l Lock) any { return nullZero(int64(l.MemberCap)) }},
		{n.OffReason, n.OffReason, func(l *Lock) any { return &l.OffReason }, func(l Lock) any { return l.OffReason }},
	}
	out := all[:0]
	for _, c := range all {
		if c.name != "" {
			out = append(out, c)
		}
	}
	return out
}

func nullZero(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func (s *Store) selectList() string {
	cols := []string{"id", "created_at"}
	for _, c := range s.columns() {
		cols = append(cols, c.read)
	}
	for _, n := range []string{s.s.Position, s.s.CapFrom, s.s.CreatedBy} {
		if n != "" {
			cols = append(cols, n)
		}
	}
	return strings.Join(cols, ", ")
}

func (s *Store) scan(r pgx.Row) (Lock, error) {
	l := Lock{Kind: KindChat, Mode: Mandatory, Source: joinlink.Own}
	dst := []any{&l.ID, &l.CreatedAt}
	for _, c := range s.columns() {
		dst = append(dst, c.scan(&l))
	}
	if s.s.Position != "" {
		dst = append(dst, &l.Position)
	}
	if s.s.CapFrom != "" {
		dst = append(dst, &l.CapFrom)
	}
	if s.s.CreatedBy != "" {
		dst = append(dst, &l.CreatedBy)
	}
	err := r.Scan(dst...)
	return l, err
}

// Locks lists every lock in the order the owner sees them.
func (s *Store) Locks(ctx context.Context) ([]Lock, error) {
	order := "created_at, id"
	if s.s.Position != "" {
		order = s.s.Position + ", id"
	}
	rows, err := s.pool.Query(ctx, "select "+s.selectList()+" from "+s.s.Table+" order by "+order)
	if err != nil {
		return nil, pgstore.Wrap("locks", err)
	}
	defer rows.Close()
	var out []Lock
	for rows.Next() {
		l, err := s.scan(rows)
		if err != nil {
			return nil, pgstore.Wrap("locks", err)
		}
		out = append(out, l)
	}
	return out, pgstore.Wrap("locks", rows.Err())
}

// Get reads one lock.
func (s *Store) Get(ctx context.Context, id int64) (Lock, error) {
	l, err := s.scan(s.pool.QueryRow(ctx, "select "+s.selectList()+" from "+s.s.Table+" where id = $1", id))
	if err != nil {
		return Lock{}, pgstore.Wrap("read lock", err)
	}
	return l, nil
}

// ForChat reads the lock of a chat.
func (s *Store) ForChat(ctx context.Context, chat int64) (Lock, error) {
	l, err := s.scan(s.pool.QueryRow(ctx, "select "+s.selectList()+" from "+s.s.Table+" where chat_id = $1 order by id limit 1", chat))
	if err != nil {
		return Lock{}, pgstore.Wrap("read lock", err)
	}
	return l, nil
}

// Add stores a new lock at the end. A chat already locked is a conflict.
func (s *Store) Add(ctx context.Context, l Lock) (Lock, error) {
	l = withDefaults(l)
	if err := l.Validate(); err != nil {
		return Lock{}, err
	}
	var names, params []string
	var args []any
	add := func(name string, v any) {
		args = append(args, v)
		names, params = append(names, name), append(params, fmt.Sprintf("$%d", len(args)))
	}
	for _, c := range s.columns() {
		add(c.name, c.value(l))
	}
	if s.s.CreatedBy != "" {
		add(s.s.CreatedBy, l.CreatedBy)
	}
	if p := s.s.Position; p != "" {
		names, params = append(names, p), append(params, "coalesce((select max("+p+") + 1 from "+s.s.Table+"), 0)")
	}
	q := "insert into " + s.s.Table + " (" + strings.Join(names, ", ") + ") values (" + strings.Join(params, ", ") + ") returning " + s.selectList()
	out, err := s.scan(s.pool.QueryRow(ctx, q, args...))
	return out, pgstore.Wrap("add lock", err)
}

func withDefaults(l Lock) Lock {
	if l.Kind == "" {
		l.Kind = KindChat
	}
	if l.Mode == "" {
		l.Mode = Mandatory
	}
	if l.Source == "" {
		l.Source = joinlink.Own
	}
	return l
}

// Patch changes one lock under a row lock.
func (s *Store) Patch(ctx context.Context, id int64, p Patch) (Lock, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Lock{}, pgstore.Wrap("patch lock", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	cur, err := s.scan(tx.QueryRow(ctx, "select "+s.selectList()+" from "+s.s.Table+" where id = $1 for update", id))
	if err != nil {
		return Lock{}, pgstore.Wrap("patch lock", err)
	}
	next := p.Apply(cur)
	if s.Check != nil {
		if err := s.Check(ctx, tx, next, p); err != nil {
			return Lock{}, err
		}
	}
	out, err := s.write(ctx, tx, next, p)
	if err != nil {
		return Lock{}, pgstore.Wrap("patch lock", err)
	}
	return out, pgstore.Wrap("patch lock", tx.Commit(ctx))
}

// write stores every column of l. Validation is the table's checks: a row
// saved before a rule existed can still be switched off or renamed.
func (s *Store) write(ctx context.Context, tx pgx.Tx, l Lock, p Patch) (Lock, error) {
	args := []any{l.ID}
	var sets []string
	for _, c := range s.columns() {
		args = append(args, c.value(l))
		sets = append(sets, fmt.Sprintf("%s = $%d", c.name, len(args)))
	}
	if p.ResetProgress && s.s.CapFrom != "" {
		sets = append(sets, s.s.CapFrom+" = now()")
	}
	if s.s.UpdatedAt != "" {
		sets = append(sets, s.s.UpdatedAt+" = now()")
	}
	q := "update " + s.s.Table + " set " + strings.Join(sets, ", ") + " where id = $1 returning " + s.selectList()
	return s.scan(tx.QueryRow(ctx, q, args...))
}

// Delete removes one lock.
func (s *Store) Delete(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "delete from "+s.s.Table+" where id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return pgstore.Wrap("delete lock", err)
}
