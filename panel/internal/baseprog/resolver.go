package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

// KeyStore holds the operator's keys, one hash field per key. Redis (redisx)
// is the production implementation.
type KeyStore interface {
	HSet(ctx context.Context, key string, fields map[string]string, ttl time.Duration) error
	HGetAll(ctx context.Context, key string) (map[string]string, error)
	HDel(ctx context.Context, key string, fields ...string) error
}

// OperatorKeysHash is the Redis hash with every operator key.
const OperatorKeysHash = "baseprog:keys"

const (
	okTTL         = 60 * time.Second
	errTTL        = 15 * time.Second
	budget        = 2 * time.Second
	maxCached     = 4000
	symbolsTTL    = 10 * time.Minute
	operatorTTL   = 15 * time.Second
	maxOperatorKs = 500
)

type cacheEntry struct {
	text   string
	status keyStatus
	until  time.Time
}

type flight struct {
	done chan struct{}
	text string
	st   keyStatus
}

// Resolver turns keys into text. Values are cached per key for 60 s (an
// error for 15 s) and a key being fetched is fetched once however many
// callers ask: a busy bot cannot turn into a stream of upstream requests.
type Resolver struct {
	gw    *Gateway
	store KeyStore
	now   func() time.Time

	mu      sync.Mutex
	cache   map[string]cacheEntry
	flights map[string]*flight

	symLoad  sync.Mutex // one refresh of the (large) symbol list at a time
	symMu    sync.Mutex
	symbols  []SymbolInfo
	symAt    time.Time
	symSet   map[string]bool
	symKeys  *keyList
	opMu     sync.Mutex
	opKeys   map[string]OperatorKey
	opAt     time.Time
	opLoaded bool

	policy *Policy // nil: the defaults
}

// NewResolver builds a resolver. store may be nil (no operator keys).
func NewResolver(gw *Gateway, store KeyStore) *Resolver {
	return &Resolver{gw: gw, store: store, now: time.Now, cache: map[string]cacheEntry{}, flights: map[string]*flight{}}
}

// Resolve answers a platform request. At most MaxKeysPerRequest keys; the
// whole call has a two second budget.
func (r *Resolver) Resolve(ctx context.Context, keys []string) panelv1.ResolveReply {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	reply := panelv1.ResolveReply{Values: map[string]string{}}
	type res struct {
		key  string
		text string
		st   keyStatus
	}
	uniq := make([]string, 0, len(keys))
	for _, k := range keys {
		if !slices.Contains(uniq, k) {
			uniq = append(uniq, k)
		}
	}
	out := make(chan res, len(uniq))
	for _, k := range uniq {
		go func() {
			t, st := r.One(ctx, k)
			out <- res{k, t, st}
		}()
	}
	for range uniq {
		x := <-out
		switch x.st {
		case statusOK:
			reply.Values[x.key] = x.text
		case statusUnknown:
			reply.Unknown = append(reply.Unknown, x.key)
		default:
			reply.Unavailable = append(reply.Unavailable, x.key)
		}
	}
	slices.Sort(reply.Unknown)
	slices.Sort(reply.Unavailable)
	return reply
}

// Preview returns live values for the guide, for this kind of viewer; a key
// without a value is nil.
func (r *Resolver) Preview(ctx context.Context, keys []string, admin bool) map[string]*string {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := make(map[string]*string, len(keys))
	for _, k := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t, st := r.one(ctx, k, admin)
			mu.Lock()
			defer mu.Unlock()
			if st == statusOK {
				out[k] = &t
			} else {
				out[k] = nil
			}
		}()
	}
	wg.Wait()
	return out
}

// One resolves a single key for a bot: public services only.
func (r *Resolver) One(ctx context.Context, raw string) (string, keyStatus) {
	return r.one(ctx, raw, false)
}

func (r *Resolver) one(ctx context.Context, raw string, admin bool) (string, keyStatus) {
	ref, ok := ParseKey(raw)
	if !ok {
		return "", statusUnknown
	}
	// Before the cache: a value kept from before a switch-off is not served.
	// "Unavailable", so a bot keeps its fallback and its text stays whole.
	if r.withheld(ctx, ref, admin) {
		return "", statusUnavailable
	}
	k := ref.String()
	if text, st, hit := r.cached(k); hit {
		return text, st
	}
	r.mu.Lock()
	if e, ok := r.cache[k]; ok && r.now().Before(e.until) {
		r.mu.Unlock()
		return e.text, e.status
	}
	f, running := r.flights[k]
	if !running {
		f = &flight{done: make(chan struct{})}
		r.flights[k] = f
	}
	r.mu.Unlock()
	if !running {
		// The fetch outlives the caller that started it: its answer is
		// cached for everyone, and the upstream call has its own timeout.
		go func() {
			fctx, cancel := context.WithTimeout(context.Background(), CallTimeout+time.Second)
			defer cancel()
			text, st := r.fetch(fctx, ref)
			ttl := okTTL
			if st != statusOK {
				ttl = errTTL
			}
			if st == statusUnknown {
				ttl = okTTL
			}
			r.mu.Lock()
			f.text, f.st = text, st
			if len(r.cache) >= maxCached {
				r.prune()
			}
			r.cache[k] = cacheEntry{text, st, r.now().Add(ttl)}
			delete(r.flights, k)
			r.mu.Unlock()
			close(f.done)
		}()
	}
	select {
	case <-f.done:
		return f.text, f.st
	case <-ctx.Done():
		return "", statusUnavailable
	}
}

func (r *Resolver) cached(k string) (string, keyStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.cache[k]
	if ok && r.now().Before(e.until) {
		return e.text, e.status, true
	}
	return "", 0, false
}

// prune drops expired entries, and if none expired, a quarter of the rest.
// Called with r.mu held.
func (r *Resolver) prune() {
	now := r.now()
	for k, e := range r.cache {
		if !now.Before(e.until) {
			delete(r.cache, k)
		}
	}
	n := len(r.cache) / 4
	if len(r.cache) >= maxCached {
		for k := range r.cache {
			if n <= 0 {
				break
			}
			delete(r.cache, k)
			n--
		}
	}
}

func (r *Resolver) fetch(ctx context.Context, ref Ref) (string, keyStatus) {
	// An operator key (its service has no built-ins, or it names a different
	// key) comes first only when it is not a built-in.
	if p, st := builtinPlanFor(ref); st == statusOK {
		if ref.Service == "currency" {
			ok, err := r.symbolKnown(ctx, ref.Name)
			if err != nil {
				return "", statusUnavailable
			}
			if !ok {
				return "", statusUnknown
			}
		}
		for _, params := range []map[string]any{p.params, p.fallback} {
			if params == nil && p.fallback != nil && len(p.params) == 0 {
				continue
			}
			var payload []byte
			if params != nil {
				payload, _ = json.Marshal(params)
			}
			body, err := r.gw.Documented(ctx, p.service, p.endpoint, payload)
			if err == nil {
				if text, err := p.format(body); err == nil && text != "" {
					return text, statusOK
				}
			}
			if p.fallback == nil {
				break
			}
		}
		return "", statusUnavailable
	}
	op, ok := r.operatorKey(ctx, ref.String())
	if !ok {
		return "", statusUnknown
	}
	text, err := r.runOperator(ctx, op)
	if err != nil {
		return "", statusUnavailable
	}
	return text, statusOK
}

func (r *Resolver) runOperator(ctx context.Context, op OperatorKey) (string, error) {
	var payload []byte
	if len(op.Params) > 0 {
		payload, _ = json.Marshal(op.Params)
	}
	body, err := r.gw.Discovered(ctx, op.Service, op.Endpoint, payload)
	if err != nil {
		return "", err
	}
	return extract(body, op.Path, op.Format)
}

// TryOperator runs an unsaved operator key against the live service, for the
// admin's «امتحان» button. It returns the key's text and a clipped raw reply.
func (r *Resolver) TryOperator(ctx context.Context, op OperatorKey) (text, rawPreview string, err error) {
	if err := op.Validate(); err != nil {
		return "", "", err
	}
	var payload []byte
	if len(op.Params) > 0 {
		payload, _ = json.Marshal(op.Params)
	}
	body, err := r.gw.Discovered(ctx, op.Service, op.Endpoint, payload)
	if err != nil {
		return "", "", err
	}
	rawPreview = string(body)
	if len(rawPreview) > 2000 {
		rawPreview = strings.ToValidUTF8(rawPreview[:2000], "") + "…"
	}
	text, err = extract(body, op.Path, op.Format)
	if err != nil {
		return "", rawPreview, badf("مقداری در این مسیر پیدا نشد")
	}
	return text, rawPreview, nil
}

// ── currency symbols ───────────────────────────────────────────────────────

// Symbols returns the live currency symbol list, cached for ten minutes; a
// stale list is kept when a refresh fails. The reply is large (thousands of
// symbols), so only one refresh runs at a time.
func (r *Resolver) Symbols(ctx context.Context) ([]SymbolInfo, error) {
	if s, ok := r.freshSymbols(); ok {
		return s, nil
	}
	r.symLoad.Lock()
	defer r.symLoad.Unlock()
	if s, ok := r.freshSymbols(); ok {
		return s, nil
	}
	body, err := r.gw.Documented(ctx, "currency", "symbols", nil)
	if err == nil {
		var doc struct {
			Symbols []struct {
				Symbol string   `json:"symbol"`
				Label  string   `json:"label"`
				Labels []string `json:"labels"`
			} `json:"symbols"`
		}
		if json.Unmarshal(body, &doc) != nil || len(doc.Symbols) == 0 {
			err = errors.New("no symbols")
		} else {
			list := make([]SymbolInfo, 0, len(doc.Symbols))
			set := make(map[string]bool, len(doc.Symbols))
			for _, s := range doc.Symbols {
				sym := strings.ToLower(strings.TrimSpace(s.Symbol))
				if !keyRE.MatchString("currency."+sym) || len("currency."+sym) > panelv1.MaxKeyLen || set[sym] {
					continue
				}
				list = append(list, SymbolInfo{sym, symbolLabel(sym, s.Label, s.Labels)})
				set[sym] = true
			}
			sorted := sortSymbols(list)
			keys := make([]KeyInfo, len(sorted))
			for i, s := range sorted {
				keys[i] = currencyKeyInfo(s)
			}
			kl := newKeyList(keys)
			r.symMu.Lock()
			r.symbols, r.symSet, r.symAt, r.symKeys = list, set, r.now(), kl
			r.symMu.Unlock()
			return list, nil
		}
	}
	r.symMu.Lock()
	defer r.symMu.Unlock()
	if r.symbols != nil {
		return r.symbols, nil
	}
	return nil, err
}

func (r *Resolver) freshSymbols() ([]SymbolInfo, bool) {
	r.symMu.Lock()
	defer r.symMu.Unlock()
	if r.symbols != nil && r.now().Sub(r.symAt) < symbolsTTL {
		return r.symbols, true
	}
	return nil, false
}

var fallbackKeyList = func() *keyList {
	keys := make([]KeyInfo, len(currencyFallback))
	for i, s := range currencyFallback {
		keys[i] = currencyKeyInfo(s)
	}
	return newKeyList(keys)
}()

// currencyKeyList is the sorted key list of the live symbols, or a short
// static one while the list cannot be had.
func (r *Resolver) currencyKeyList(ctx context.Context) *keyList {
	if _, err := r.Symbols(ctx); err == nil {
		r.symMu.Lock()
		defer r.symMu.Unlock()
		if r.symKeys != nil {
			return r.symKeys
		}
	}
	return fallbackKeyList
}

func (r *Resolver) symbolKnown(ctx context.Context, sym string) (bool, error) {
	if _, err := r.Symbols(ctx); err != nil {
		return false, err
	}
	r.symMu.Lock()
	defer r.symMu.Unlock()
	return r.symSet[sym], nil
}

// ── operator keys ──────────────────────────────────────────────────────────

func (r *Resolver) loadOperator(ctx context.Context) map[string]OperatorKey {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if r.opLoaded && r.now().Sub(r.opAt) < operatorTTL {
		return r.opKeys
	}
	if r.store == nil {
		return nil
	}
	all, err := r.store.HGetAll(ctx, OperatorKeysHash)
	if err != nil {
		return r.opKeys // keep the last good set
	}
	m := make(map[string]OperatorKey, len(all))
	for k, v := range all {
		var op OperatorKey
		if json.Unmarshal([]byte(v), &op) == nil && op.Key == k {
			m[k] = op
		}
	}
	r.opKeys, r.opAt, r.opLoaded = m, r.now(), true
	return m
}

func (r *Resolver) operatorKey(ctx context.Context, k string) (OperatorKey, bool) {
	op, ok := r.loadOperator(ctx)[k]
	return op, ok
}

func (r *Resolver) operatorKeys(ctx context.Context) []OperatorKey {
	m := r.loadOperator(ctx)
	out := make([]OperatorKey, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b OperatorKey) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// OperatorKeys lists the operator's keys.
func (r *Resolver) OperatorKeys(ctx context.Context) []OperatorKey { return r.operatorKeys(ctx) }

func (r *Resolver) forgetOperator() {
	r.opMu.Lock()
	r.opLoaded = false
	r.opMu.Unlock()
	r.mu.Lock()
	r.cache = map[string]cacheEntry{}
	r.mu.Unlock()
}

// SaveOperator validates and stores an operator key.
func (r *Resolver) SaveOperator(ctx context.Context, op OperatorKey) error {
	if r.store == nil {
		return errors.New("store unavailable")
	}
	if err := op.Validate(); err != nil {
		return err
	}
	if len(r.loadOperator(ctx)) >= maxOperatorKs {
		if _, exists := r.operatorKey(ctx, op.Key); !exists {
			return badf("تعداد کلیدها به سقف رسیده است")
		}
	}
	b, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if err := r.store.HSet(ctx, OperatorKeysHash, map[string]string{op.Key: string(b)}, 0); err != nil {
		return err
	}
	r.forgetOperator()
	return nil
}

// DeleteOperator removes an operator key.
func (r *Resolver) DeleteOperator(ctx context.Context, key string) error {
	if r.store == nil {
		return errors.New("store unavailable")
	}
	if err := r.store.HDel(ctx, OperatorKeysHash, strings.ToLower(strings.TrimSpace(key))); err != nil {
		return err
	}
	r.forgetOperator()
	return nil
}
