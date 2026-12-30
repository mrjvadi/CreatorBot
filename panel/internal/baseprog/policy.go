package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// Access is who may use a service. Public is everybody; Private is the
// platform's own admins, who also have everything that is public.
type Access struct {
	Private bool `json:"private"`
	Public  bool `json:"public"`
}

// Allows is the one decision every door uses. A bot is never an admin: all
// products share one bus identity, so a bot cannot be told to be the owner's.
func (a Access) Allows(admin bool) bool { return a.Public || admin && a.Private }

// DefaultAccess is what applies while nothing is stored: a documented service
// is open to everybody, one nobody has documented is the admins' only.
func DefaultAccess(service string) Access {
	_, documented := Doc(service)
	return Access{Private: true, Public: documented}
}

// Storage is what the switches and check results need of Redis.
type Storage interface {
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string, time.Duration) error
}

// accessTTL is how long another panel replica may still act on an old switch.
const accessTTL = 30 * time.Second

func accessKey(service string) string { return "baseprog:access:" + service }

type accessEntry struct {
	access Access
	until  time.Time
}

// Policy holds the switches. A nil Policy (no Redis in this install, so
// nothing can have been stored) answers the defaults.
type Policy struct {
	db  Storage
	now func() time.Time

	mu    sync.Mutex
	cache map[string]accessEntry
	saves uint64 // a read that started before a save must not undo it
}

// NewPolicy builds a policy over db.
func NewPolicy(db Storage) *Policy {
	return &Policy{db: db, now: time.Now, cache: map[string]accessEntry{}}
}

// Read returns a service's switches. When the store cannot be read it answers
// the last known value; with none known, everything is off and known is false.
// It is never guessed to be public.
func (p *Policy) Read(ctx context.Context, service string) (access Access, known bool) {
	if p == nil {
		return DefaultAccess(service), true
	}
	p.mu.Lock()
	last, had := p.cache[service]
	saves := p.saves
	p.mu.Unlock()
	if had && p.now().Before(last.until) {
		return last.access, true
	}
	raw, err := p.db.Get(ctx, accessKey(service))
	switch {
	case errors.Is(err, redisx.ErrNil):
		access = DefaultAccess(service)
	case err != nil || json.Unmarshal([]byte(raw), &access) != nil:
		return last.access, had
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.saves != saves {
		if now, ok := p.cache[service]; ok {
			return now.access, true
		}
		return access, true
	}
	p.cache[service] = accessEntry{access, p.now().Add(accessTTL)}
	return access, true
}

// Allows reports whether the service may be used by this kind of person.
func (p *Policy) Allows(ctx context.Context, service string, admin bool) bool {
	a, _ := p.Read(ctx, service)
	return a.Allows(admin)
}

// Save stores a service's switches; this replica obeys them at once.
func (p *Policy) Save(ctx context.Context, service string, a Access) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := p.db.Set(ctx, accessKey(service), string(b), 0); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saves++
	p.cache[service] = accessEntry{a, p.now().Add(accessTTL)}
	return nil
}

// UseStore makes the resolver obey the service switches kept in db.
func (r *Resolver) UseStore(db Storage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.policy == nil && db != nil {
		r.policy = NewPolicy(db)
	}
}

// Policy returns the switches in force; nil answers the defaults.
func (r *Resolver) Policy() *Policy {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.policy
}

// withheld reports whether a key belongs to a service this caller may not use.
// A key of no known service stays "unknown" and asks nothing upstream. An
// operator's key follows the service it calls (the first part of its name).
func (r *Resolver) withheld(ctx context.Context, ref Ref, admin bool) bool {
	if _, documented := Doc(ref.Service); !documented {
		if _, operator := r.operatorKey(ctx, ref.String()); !operator {
			return false
		}
	}
	return !r.Policy().Allows(ctx, ref.Service, admin)
}
