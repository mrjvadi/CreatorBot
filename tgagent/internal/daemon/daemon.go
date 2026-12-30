// Package daemon is tgagentd's logic: it holds Telegram user accounts, connects
// each lazily, and answers the svc.v1.tgagent.* subjects. It talks to NATS only
// through the Handlers map, so tests drive it with or without a broker.
package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/login"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/tags"
	"github.com/mrjvadi/tgagent/internal/toolerr"
	"github.com/mrjvadi/tgagent/internal/vault"
)

// Conn is one connected account.
type Conn struct {
	Agent *agent.Agent
	// LogOut ends the Telegram session (auth.logOut).
	LogOut func(ctx context.Context) error
	// Close disconnects.
	Close func()
}

// Connector opens an account's connection. The real one uses gotd; tests
// supply a fake.
type Connector func(ctx context.Context, name string, h home.Home) (*Conn, error)

// Config wires a Daemon.
type Config struct {
	Store accounts.Store
	// Master is SERVICE_HMAC_SECRET; callers' service keys derive from it. Empty
	// means every request is refused.
	Master    string
	Connector Connector
	Logins    *login.Manager
	// AdminServices may use the admin subjects (default: panel).
	AdminServices []string
	// Idle disconnects an account unused for this long (default 10m).
	Idle time.Duration
	Now  func() time.Time
	Log  *slog.Logger
}

type acct struct {
	cmu      sync.Mutex // serializes connect/disconnect
	conn     *Conn
	lock     *home.Lock
	inflight int
	removing bool
	lastUse  time.Time
}

// Daemon is the service.
type Daemon struct {
	cfg Config

	mu    sync.Mutex
	accts map[string]*acct

	fmu   sync.Mutex
	flows map[string]string // flow_id -> account name

	tagMu  sync.Mutex // serializes every change to tags.json and to accounts' tag lists
	reader *tags.Reader
	joiner *Joiner
}

// New builds a Daemon.
func New(cfg Config) *Daemon {
	if cfg.Idle <= 0 {
		cfg.Idle = 10 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if len(cfg.AdminServices) == 0 {
		cfg.AdminServices = []string{tgagentv1.AdminService}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	d := &Daemon{cfg: cfg, accts: map[string]*acct{}, flows: map[string]string{}}
	d.reader = &tags.Reader{Root: cfg.Store.Root, Log: cfg.Log}
	d.joiner = newJoiner(d)
	return d
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// ── authorization ──────────────────────────────────────────────────────────

func deriveKey(master, id string) string {
	m := hmac.New(sha256.New, []byte(master))
	m.Write([]byte(id))
	return hex.EncodeToString(m.Sum(nil))
}

func fail(code errorsv1.Code, reason, msg string) *errorsv1.Error {
	return errorsv1.New(code, msg).WithReason(reason)
}

func (d *Daemon) verify(c tgagentv1.Caller) bool {
	if d.cfg.Master == "" || c.ServiceID == "" {
		return false
	}
	return hmac.Equal([]byte(deriveKey(d.cfg.Master, c.ServiceID)), []byte(c.ServiceKey))
}

func (d *Daemon) isAdminService(id string) bool {
	for _, s := range d.cfg.AdminServices {
		if s == id {
			return true
		}
	}
	return false
}

// authAdmin checks the key, then that the caller is the panel, then the actor.
// A wrong key and an unknown service look the same to the caller.
func (d *Daemon) authAdmin(a tgagentv1.Admin) *errorsv1.Error {
	if a.Caller.Validate() != nil || !d.verify(a.Caller) {
		return fail(errorsv1.CodeUnauthenticated, tgagentv1.ReasonCallerNotAllowed, "caller not allowed")
	}
	if !d.isAdminService(a.Caller.ServiceID) {
		return fail(errorsv1.CodePermissionDenied, tgagentv1.ReasonNotAdmin, "admin subjects are for the panel only")
	}
	if a.Actor <= 0 {
		return fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonActorRequired, "actor is required")
	}
	return nil
}

func invalid(err error) *errorsv1.Error {
	return fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonInvalidInput, "invalid request")
}

// ── connections ────────────────────────────────────────────────────────────

func (d *Daemon) acquire(ctx context.Context, name string) (*acct, *errorsv1.Error) {
	h, err := d.cfg.Store.Home(name)
	if err != nil {
		return nil, fail(errorsv1.CodeNotFound, tgagentv1.ReasonAccountNotFound, "account not found")
	}
	d.mu.Lock()
	a := d.accts[name]
	if a == nil {
		a = &acct{}
		d.accts[name] = a
	}
	if a.removing {
		d.mu.Unlock()
		return nil, fail(errorsv1.CodeConflict, tgagentv1.ReasonInUse, "account is being removed")
	}
	a.inflight++
	d.mu.Unlock()

	a.cmu.Lock()
	defer a.cmu.Unlock()
	if a.conn == nil {
		lock, err := h.Lock()
		if err != nil {
			d.release(a)
			return nil, fail(errorsv1.CodeConflict, tgagentv1.ReasonAccountBusy, "the account is in use by another process")
		}
		c, err := d.cfg.Connector(ctx, name, h)
		if err != nil {
			lock.Close()
			d.release(a)
			var te *errorsv1.Error
			if errors.As(err, &te) {
				return nil, te
			}
			d.cfg.Log.Warn("connect failed", "account", name)
			return nil, fail(errorsv1.CodeUnavailable, tgagentv1.ReasonTelegramUnreachable, "could not connect to Telegram")
		}
		a.conn, a.lock = c, lock
	}
	return a, nil
}

func (d *Daemon) release(a *acct) {
	d.mu.Lock()
	a.inflight--
	a.lastUse = d.cfg.Now()
	d.mu.Unlock()
}

// Sweep disconnects idle accounts and expires abandoned logins.
func (d *Daemon) Sweep() {
	if d.cfg.Logins != nil {
		d.cfg.Logins.Sweep()
	}
	now := d.cfg.Now()
	d.mu.Lock()
	var idle []*acct
	for _, a := range d.accts {
		if a.conn != nil && a.inflight == 0 && !a.removing && now.Sub(a.lastUse) >= d.cfg.Idle {
			idle = append(idle, a)
		}
	}
	d.mu.Unlock()
	for _, a := range idle {
		if !a.cmu.TryLock() {
			continue
		}
		d.mu.Lock()
		ok := a.conn != nil && a.inflight == 0 && !a.removing
		d.mu.Unlock()
		if ok {
			a.conn.Close()
			a.lock.Close()
			a.conn, a.lock = nil, nil
		}
		a.cmu.Unlock()
	}
}

// Connected reports whether the account currently holds a connection.
func (d *Daemon) Connected(name string) bool {
	d.mu.Lock()
	a := d.accts[name]
	d.mu.Unlock()
	if a == nil {
		return false
	}
	a.cmu.Lock()
	defer a.cmu.Unlock()
	return a.conn != nil
}

// Close disconnects everything (shutdown).
func (d *Daemon) Close() {
	d.mu.Lock()
	all := make([]*acct, 0, len(d.accts))
	for _, a := range d.accts {
		all = append(all, a)
	}
	d.mu.Unlock()
	for _, a := range all {
		a.cmu.Lock()
		if a.conn != nil {
			a.conn.Close()
			a.lock.Close()
			a.conn, a.lock = nil, nil
		}
		a.cmu.Unlock()
	}
}

// ── call ───────────────────────────────────────────────────────────────────

func mapToolErr(t *toolerr.Error) *errorsv1.Error {
	code := errorsv1.CodeInternal
	switch t.Code {
	case toolerr.InvalidInput:
		code = errorsv1.CodeInvalidArgument
	case toolerr.PolicyRefused:
		code = errorsv1.CodePermissionDenied
	case toolerr.FloodWait, toolerr.RecipientCap:
		code = errorsv1.CodeResourceExhausted
	case toolerr.NotFound:
		code = errorsv1.CodeNotFound
	case toolerr.Unsupported:
		code = errorsv1.CodeFailedPrecondition
	case toolerr.Timeout:
		code = errorsv1.CodeDeadlineExceeded
	case toolerr.Telegram:
		code = errorsv1.CodeUnavailable
	}
	e := errorsv1.New(code, t.Message).WithReason(t.Code)
	if t.RetryAfterSeconds > 0 {
		e = e.WithDetail(tgagentv1.DetailRetryAfter, itoa(t.RetryAfterSeconds)).WithRetryable(false)
	}
	return e
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// root is the data directory root. A Daemon built without a Store (the
// DefaultPolicyFn shim) derives it from the account directory, which is always
// <root>/accounts/<name>.
func (d *Daemon) root(h home.Home) home.Home {
	if d.cfg.Store.Root.Dir != "" {
		return d.cfg.Store.Root
	}
	return home.Home{Dir: filepath.Dir(filepath.Dir(h.Dir))}
}

func (d *Daemon) tagReader(h home.Home) *tags.Reader {
	if d.reader != nil && d.reader.Root.Dir != "" {
		return d.reader
	}
	return &tags.Reader{Root: d.root(h), Log: d.cfg.Log}
}

// effective is the policy in force for the account in h: its own policy plus
// its tags (policy.Effective, TAGS.md T3). Everything is read now, so a changed
// or removed tag applies to the next decision. An unreadable own policy is an
// error (callers fail closed); an unreadable tags.json or config just means no
// tags (T6).
func (d *Daemon) effective(h home.Home) (policy.Result, error) {
	own, err := policy.Load(h)
	if err != nil {
		return policy.Result{}, err
	}
	cfg, cerr := accounts.LoadConfig(h)
	if cerr != nil {
		cfg = accounts.Config{}
	}
	return policy.Effective(own, d.tagReader(h).Layers(cfg.Tags)), nil
}

func (d *Daemon) policyFn(h home.Home) func() policy.Policy {
	return func() policy.Policy {
		r, err := d.effective(h)
		if err != nil {
			deny := []string{}
			return policy.Policy{WriteAllow: &deny} // fail closed
		}
		return r.Policy
	}
}

func (d *Daemon) call(ctx context.Context, req tgagentv1.CallRequest) (tgagentv1.CallReply, *errorsv1.Error) {
	var zero tgagentv1.CallReply
	if req.Caller.Validate() != nil || !d.verify(req.Caller) {
		return zero, fail(errorsv1.CodeUnauthenticated, tgagentv1.ReasonCallerNotAllowed, "caller not allowed")
	}
	if req.Validate() != nil {
		return zero, invalid(nil)
	}
	if req.Caller.ServiceID == tgagentv1.CallerEmojiSearch {
		var e *errorsv1.Error
		if req, e = d.emojiSearch(req); e != nil {
			return zero, e
		}
	}
	h, err := d.cfg.Store.Home(req.Account)
	if err != nil || !d.cfg.Store.Exists(req.Account) {
		return zero, fail(errorsv1.CodeNotFound, tgagentv1.ReasonAccountNotFound, "account not found")
	}
	res, err := d.effective(h)
	if err != nil || !res.Policy.AllowCaller(req.Caller.ServiceID) {
		// Reads and writes alike need the caller listed. A broken policy file
		// refuses everyone.
		return zero, fail(errorsv1.CodePermissionDenied, tgagentv1.ReasonCallerNotAllowed, "caller not allowed for this account")
	}
	if !agent.HasTool(req.Tool) {
		return zero, fail(errorsv1.CodeInvalidArgument, tgagentv1.ReasonUnknownTool, "unknown tool")
	}
	if !vault.Exists(h) {
		return zero, fail(errorsv1.CodeFailedPrecondition, tgagentv1.ReasonNotLoggedIn, "account is not logged in")
	}
	a, e := d.acquire(ctx, req.Account)
	if e != nil {
		return zero, e
	}
	defer d.release(a)

	out, terr := a.conn.Agent.Call(agent.WithCaller(ctx, req.Caller.ServiceID), req.Tool, req.Args)
	st := accounts.LoadState(h)
	st.LastUsed = d.cfg.Now()
	if terr != nil && terr.Code == toolerr.FloodWait && terr.RetryAfterSeconds > 0 {
		st.FloodUntil = d.cfg.Now().Add(time.Duration(terr.RetryAfterSeconds) * time.Second)
	}
	_ = accounts.SaveState(h, st)
	if terr != nil {
		return zero, mapToolErr(terr)
	}
	raw, err := jsonMarshal(out)
	if err != nil {
		return zero, fail(errorsv1.CodeInternal, "internal", "internal error")
	}
	return tgagentv1.CallReply{Result: raw}, nil
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (d *Daemon) adminAudit(h home.Home, tool string, actor int64, outcome string) {
	_ = audit.New(h).Log(audit.Entry{Time: d.cfg.Now().UTC(), Tool: tool, Actor: actor, Outcome: outcome})
}
