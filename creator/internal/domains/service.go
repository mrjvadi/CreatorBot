package domains

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Store is the slice of storage the domain service needs. Declared here, by
// the consumer; *store.Store implements it.
type Store interface {
	Backfiller

	// ProductSlug is the slug of the product an instance runs.
	ProductSlug(ctx context.Context, instance string) (string, error)

	// Domain reads the non-removed row for a host.
	Domain(ctx context.Context, host string) (Domain, error)
	// Domains lists an instance's non-removed hosts, default first.
	Domains(ctx context.Context, instance string) ([]Domain, error)

	// AddCustom inserts a pending custom host, refusing with ErrTaken when a
	// non-removed row has the host (on any instance), with ErrPlanNoDomains
	// when the instance's plan allows none and with ErrLimit when the
	// instance already holds as many as its plan allows. def is the limit for
	// a plan that sets none.
	AddCustom(ctx context.Context, instance, host, token string, def int, at time.Time) (Domain, error)

	// Quota is the number of custom domains the instance's current plan
	// allows (def when it sets none) and how many it holds that are not
	// removed.
	Quota(ctx context.Context, instance string, def int) (limit, used int, err error)

	// SetPreferred makes an active host the instance's preferred one,
	// recomputes the canonical host in the same transaction and says whether
	// it changed. ErrNotFound for an unknown host, ErrNotActive otherwise.
	SetPreferred(ctx context.Context, instance, host string, at time.Time) (Domain, bool, error)

	// Apply writes a check's outcome to a host that is still in state from,
	// (a removed host loses its preference), recomputes the instance's canonical
	// host in the same transaction, and
	// says whether the canonical host changed. ErrNotFound if the row is no
	// longer in state from.
	Apply(ctx context.Context, host, from string, u Update, at time.Time) (Domain, bool, error)

	// Due lists custom hosts to re-check: an active one when its last
	// confirmation is older than activeBefore, any other when its last
	// attempt is older than otherBefore.
	Due(ctx context.Context, activeBefore, otherBefore time.Time, limit int) ([]Domain, error)

	// EndForRemovedInstances removes the custom hosts of instances that are
	// gone, freeing the names. It returns how many.
	EndForRemovedInstances(ctx context.Context, at time.Time) (int, error)

	// Routed reads a non-removed host together with its live instance.
	// ErrNotFound for an unknown host and for one whose instance is removed
	// or lapsed at now.
	Routed(ctx context.Context, host string, now time.Time) (Routed, error)

	// PendingReconfigures lists running instances whose agent has not yet been
	// told their canonical host.
	PendingReconfigures(ctx context.Context, limit int) ([]Reconfigure, error)
	// AckReconfigure records that the agent accepted the command sent for seq.
	AckReconfigure(ctx context.Context, instance string, seq int) error
}

// Routed is a host joined to the instance behind it.
type Routed struct {
	Domain
	Server        string
	Upstream      string
	CanonicalHost string
	Product       string // the slug of the instance's product
}

// Reconfigure is one outstanding "tell the agent the new public URL".
type Reconfigure struct {
	Instance      string
	Server        string
	Seq           int
	CanonicalHost string // "" when the instance has no canonical host
}

// Reconfigurer tells an agent an instance's public URL changed. It is
// agentclient's reconfigure, behind the key it was handed.
type Reconfigurer interface {
	Reconfigure(ctx context.Context, key, serverID, instanceID, publicURL string) error
}

// Config is what the service needs to know that is not code.
type Config struct {
	// BotsDomain switches the feature on: empty means off.
	BotsDomain string
	// Live, when set, replaces BotsDomain, EdgeTarget and EdgeIPs with what
	// they are now: the operator changes them without a restart.
	Live        func() Zone
	Products    Products // which products get addresses at all
	EdgeTarget  string   // default edge.<BotsDomain>
	PanelDomain string   // optional; customer hosts may not be under it
	EdgeIPs     []string

	Recheck        time.Duration // how often an active host is re-confirmed (6h)
	PendingRecheck time.Duration // how often anything else is tried (10m)
	DanglingGrace  time.Duration // dangling this long is removed (72h)
	PendingTTL     time.Duration // pending/verified this long is removed (7d)
	PerInstance    int           // custom domains per instance (3)
	SyncTimeout    time.Duration // the edge.allow synchronous re-check (5s)

	Salt          []byte // keys the default slugs; empty switches Backfill off
	BackfillBatch int    // existing instances named per pass (1)
}

func (c Config) withDefaults() Config {
	c.BotsDomain = strings.ToLower(strings.Trim(strings.TrimSpace(c.BotsDomain), "."))
	c.PanelDomain = strings.ToLower(strings.Trim(strings.TrimSpace(c.PanelDomain), "."))
	c.EdgeTarget = strings.ToLower(strings.Trim(strings.TrimSpace(c.EdgeTarget), "."))
	if c.EdgeTarget == "" && c.BotsDomain != "" {
		c.EdgeTarget = "edge." + c.BotsDomain
	}
	if c.Recheck <= 0 {
		c.Recheck = 6 * time.Hour
	}
	if c.PendingRecheck <= 0 {
		c.PendingRecheck = 10 * time.Minute
	}
	if c.DanglingGrace <= 0 {
		c.DanglingGrace = 72 * time.Hour
	}
	if c.PendingTTL <= 0 {
		c.PendingTTL = 7 * 24 * time.Hour
	}
	if c.PerInstance <= 0 {
		c.PerInstance = 3
	}
	if c.SyncTimeout <= 0 {
		c.SyncTimeout = 5 * time.Second
	}
	if c.BackfillBatch <= 0 {
		c.BackfillBatch = 1
	}
	return c
}

// Service is the domain lifecycle.
type Service struct {
	store   Store
	checker *Checker
	reconf  Reconfigurer
	now     func() time.Time
	cfg     Config
	log     *slog.Logger
}

// New builds the service. With an empty BotsDomain it is valid and off.
func New(s Store, checker *Checker, reconf Reconfigurer, now func() time.Time, cfg Config, log *slog.Logger) (*Service, error) {
	switch {
	case s == nil || checker == nil || reconf == nil:
		return nil, fmt.Errorf("domains: a store, a checker and a reconfigurer are all required")
	case now == nil:
		return nil, fmt.Errorf("domains: a clock is required")
	}
	if log == nil {
		log = slog.Default()
	}
	cfg = cfg.withDefaults()
	return &Service{
		store: s, checker: checker, reconf: reconf, now: now, cfg: cfg, log: log,
	}, nil
}

// Zone is the platform's address space: the domain the bots' hosts are under
// (empty: the feature is off), the CNAME target, and the edges' addresses.
type Zone struct {
	BotsDomain, EdgeTarget string
	EdgeIPs                []string
}

func (s *Service) zone() Zone {
	if s.cfg.Live == nil {
		return Zone{BotsDomain: s.cfg.BotsDomain, EdgeTarget: s.cfg.EdgeTarget, EdgeIPs: s.cfg.EdgeIPs}
	}
	z := s.cfg.Live()
	if z.EdgeTarget == "" && z.BotsDomain != "" {
		z.EdgeTarget = "edge." + z.BotsDomain
	}
	return z
}

// Enabled reports whether custom domains and default subdomains exist at all.
func (s *Service) Enabled() bool { return s.zone().BotsDomain != "" }

// EdgeTarget is the CNAME target to show customers.
func (s *Service) EdgeTarget() string { return s.zone().EdgeTarget }

func (s *Service) limits() Limits {
	return Limits{DanglingGrace: s.cfg.DanglingGrace, PendingTTL: s.cfg.PendingTTL}
}

func (s *Service) off() error {
	return refuse(ReasonDisabled, "custom domains are not enabled on this platform")
}

// ── customer operations ────────────────────────────────────────────────────

// Add registers a custom host on an instance. The caller has already checked
// that the user owns the instance.
func (s *Service) Add(ctx context.Context, instance, raw string) (Domain, error) {
	if !s.Enabled() {
		return Domain{}, s.off()
	}
	host, err := Normalize(raw)
	if err != nil {
		return Domain{}, err
	}
	z := s.zone()
	if err := (Policy{Zones: []string{z.BotsDomain, s.cfg.PanelDomain, z.EdgeTarget}}).Check(host); err != nil {
		return Domain{}, err
	}
	if served, err := s.Serves(ctx, instance); err != nil {
		return Domain{}, err
	} else if !served {
		return Domain{}, refuse(ReasonNoWebPage, "this bot has no public web page")
	}
	if cur, err := s.store.Domain(ctx, host); err == nil {
		if cur.Instance == instance {
			return Domain{}, refuse(ReasonAlreadyAdded, "this domain is already on your bot")
		}
		return Domain{}, refuse(ReasonTaken, "this domain is already used by another bot")
	} else if !isNotFound(err) {
		return Domain{}, err
	}
	token, err := NewToken()
	if err != nil {
		return Domain{}, err
	}
	d, err := s.store.AddCustom(ctx, instance, host, token, s.cfg.PerInstance, s.now())
	switch {
	case isErr(err, ErrTaken):
		return Domain{}, refuse(ReasonTaken, "this domain is already used by another bot")
	case isErr(err, ErrPlanNoDomains):
		return Domain{}, refuse(ReasonPlanNoDomains, "this plan does not include custom domains")
	case isErr(err, ErrLimit):
		limit, _, qerr := s.store.Quota(ctx, instance, s.cfg.PerInstance)
		if qerr != nil {
			limit = s.cfg.PerInstance
		}
		return Domain{}, refuse(ReasonLimit, "this plan allows at most %d custom domains", limit)
	case err != nil:
		return Domain{}, err
	}
	return d, nil
}

// Verify checks a host's DNS now and applies what it finds.
func (s *Service) Verify(ctx context.Context, instance, raw string) (Domain, error) {
	d, err := s.mine(ctx, instance, raw)
	if err != nil {
		return Domain{}, err
	}
	if d.Kind != KindCustom {
		return d, nil // a default host has nothing to verify
	}
	return s.check(ctx, d)
}

// Remove ends a custom host. A default host cannot be removed.
func (s *Service) Remove(ctx context.Context, instance, raw string) (Domain, error) {
	d, err := s.mine(ctx, instance, raw)
	if err != nil {
		return Domain{}, err
	}
	if d.Kind != KindCustom {
		return Domain{}, refuse(ReasonDefaultKept, "the platform's own address for your bot cannot be removed")
	}
	for range 3 {
		out, _, err := s.store.Apply(ctx, d.Host, d.State, Update{State: StateRemoved}, s.now())
		if err == nil {
			s.log.Info("domain removed by its owner", "host", d.Host, "instance", instance)
			return out, nil
		}
		if !isNotFound(err) {
			return Domain{}, err
		}
		// Its state moved under us (a check ran). Read it again and retry.
		if d, err = s.mine(ctx, instance, raw); err != nil {
			return Domain{}, err
		}
	}
	return Domain{}, fmt.Errorf("domains: remove %s: kept changing underneath", d.Host)
}

// Main makes a host the owner's main address: the default host, or a custom
// host that is active. The caller has already checked that the user owns the
// instance. Picking the host that is already canonical changes nothing and
// restarts nothing.
func (s *Service) Main(ctx context.Context, instance, raw string) (Domain, error) {
	d, err := s.mine(ctx, instance, raw)
	if err != nil {
		return Domain{}, err
	}
	notActive := refuse(ReasonNotActive, "only an active domain can be the main address")
	if d.State != StateActive {
		return Domain{}, notActive
	}
	out, changed, err := s.store.SetPreferred(ctx, instance, d.Host, s.now())
	if err != nil {
		if isErr(err, ErrNotActive) {
			return Domain{}, notActive
		}
		if isNotFound(err) {
			return Domain{}, &Refusal{Reason: ReasonUnknownHost, Message: "this bot has no such domain", NotFound: true}
		}
		return Domain{}, err
	}
	if changed {
		s.log.Info("main address chosen; the agent will be reconfigured", "host", d.Host, "instance", instance)
	}
	return out, nil
}

// Quota is how many custom domains the instance's plan allows and how many it
// has. Zero and zero when the feature is off.
func (s *Service) Quota(ctx context.Context, instance string) (limit, used int, err error) {
	if !s.Enabled() {
		return 0, 0, nil
	}
	return s.store.Quota(ctx, instance, s.cfg.PerInstance)
}

// PlanLimit is the effective custom-domain limit of a plan that sets max (nil:
// the platform's default). Zero when the feature is off.
func (s *Service) PlanLimit(max *int) int {
	if !s.Enabled() {
		return 0
	}
	if max != nil {
		return *max
	}
	return s.cfg.PerInstance
}

// List returns an instance's non-removed hosts. Empty when the feature is off.
func (s *Service) List(ctx context.Context, instance string) ([]Domain, error) {
	if !s.Enabled() {
		return nil, nil
	}
	return s.store.Domains(ctx, instance)
}

func (s *Service) mine(ctx context.Context, instance, raw string) (Domain, error) {
	if !s.Enabled() {
		return Domain{}, s.off()
	}
	host, err := Normalize(raw)
	if err != nil {
		return Domain{}, err
	}
	d, err := s.store.Domain(ctx, host)
	if err != nil {
		if isNotFound(err) {
			return Domain{}, &Refusal{Reason: ReasonUnknownHost, Message: "this bot has no such domain", NotFound: true}
		}
		return Domain{}, err
	}
	if d.Instance != instance {
		// Another bot's host is "not found" to everyone else.
		return Domain{}, &Refusal{Reason: ReasonUnknownHost, Message: "this bot has no such domain", NotFound: true}
	}
	return d, nil
}

// check runs DNS for one custom host and writes the outcome.
func (s *Service) check(ctx context.Context, d Domain) (Domain, error) {
	checker := *s.checker
	if s.cfg.Live != nil {
		z := s.zone()
		checker.EdgeTarget, checker.EdgeIPs = z.EdgeTarget, z.EdgeIPs
	}
	f := checker.Check(ctx, d.Host, d.TXTValue)
	now := s.now()
	u := Decide(d, f, now, s.limits())
	out, changed, err := s.store.Apply(ctx, d.Host, d.State, u, now)
	if err != nil {
		if isNotFound(err) {
			// Moved under us (removed, or another replica's check won): the
			// row as it is now is the answer.
			if cur, e := s.store.Domain(ctx, d.Host); e == nil {
				return cur, nil
			}
			return Domain{}, &Refusal{Reason: ReasonUnknownHost, Message: "this bot has no such domain", NotFound: true}
		}
		return Domain{}, err
	}
	if u.State != d.State {
		s.log.Info("domain moved", "host", d.Host, "instance", d.Instance, "from", d.State, "to", u.State, "failure", u.Failure)
	}
	if changed {
		s.log.Info("canonical host changed; the agent will be reconfigured", "instance", d.Instance)
	}
	return out, nil
}

// ── the loops ──────────────────────────────────────────────────────────────

// Recheck is one pass of the DNS loop: free the names of instances that are
// gone, then re-check every host that is due. It returns how many it checked.
func (s *Service) Recheck(ctx context.Context, limit int) (int, error) {
	if !s.Enabled() {
		return 0, nil
	}
	now := s.now()
	if n, err := s.store.EndForRemovedInstances(ctx, now); err != nil {
		return 0, err
	} else if n > 0 {
		s.log.Info("domains of removed instances ended", "count", n)
	}
	due, err := s.store.Due(ctx, now.Add(-s.cfg.Recheck), now.Add(-s.cfg.PendingRecheck), limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range due {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if _, err := s.check(ctx, d); err != nil {
			s.log.Error("domain check failed", "host", d.Host, "err", err)
			continue
		}
		n++
	}
	return n, nil
}

// PushReconfigures tells agents about canonical hosts they have not heard.
//
// Each command's key is domain:<instance>:<host>:<seq>. The sequence is bumped
// in the same transaction as the canonical flag, so one change is one key
// however many times it is retried, and the agent (which deduplicates on keys)
// restarts the container once per change. Acked only after the agent accepts;
// a failure leaves the marker and the next pass sends the identical command.
func (s *Service) PushReconfigures(ctx context.Context, limit int) (int, error) {
	if !s.Enabled() {
		return 0, nil
	}
	pending, err := s.store.PendingReconfigures(ctx, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		host := r.CanonicalHost
		if host == "" {
			host = "-"
		}
		key := fmt.Sprintf("domain:%s:%s:%d", r.Instance, host, r.Seq)
		if err := s.reconf.Reconfigure(ctx, key, r.Server, r.Instance, PublicURL(r.CanonicalHost)); err != nil {
			s.log.Error("reconfigure not accepted; will retry", "instance", r.Instance, "key", key, "err", err)
			continue
		}
		if err := s.store.AckReconfigure(ctx, r.Instance, r.Seq); err != nil {
			s.log.Error("reconfigure accepted but not recorded; the same key will be sent again", "instance", r.Instance, "err", err)
			continue
		}
		n++
	}
	return n, nil
}

// ── the edge ───────────────────────────────────────────────────────────────

// Allow answers "may a certificate be obtained for this host".
//
// True for the default host of a live instance, and for an active custom host
// whose DNS was confirmed within the last Recheck. An older confirmation is
// not trusted: the check is repeated right now, with a short timeout, and the
// answer is true only if the host is still active afterwards. Pending,
// verified, dangling and removed hosts are never allowed.
func (s *Service) Allow(ctx context.Context, raw string) bool {
	if !s.Enabled() {
		return false
	}
	host, err := Normalize(raw)
	if err != nil {
		return false
	}
	now := s.now()
	r, err := s.store.Routed(ctx, host, now)
	if err != nil || !s.cfg.Products.Serves(r.Product) {
		return false
	}
	if r.Kind == KindDefault {
		return true
	}
	if r.State != StateActive {
		return false
	}
	if !r.ConfirmedAt.IsZero() && now.Sub(r.ConfirmedAt) <= s.cfg.Recheck {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, s.cfg.SyncTimeout)
	defer cancel()
	d, err := s.check(cctx, r.Domain)
	// Only a conclusive, successful check counts: an unreachable resolver
	// leaves the state alone but also leaves the confirmation stale.
	return err == nil && d.State == StateActive && now.Sub(d.ConfirmedAt) <= s.cfg.Recheck
}

// Route is where a host's requests go.
type Route struct {
	Found     bool
	Host      string
	Instance  string
	Server    string
	Upstream  string
	Canonical string // the instance's public URL
}

// Route answers "where does this host go".
//
// Served: the default host and any custom host that is active or dangling, of
// an instance that is neither removed nor lapsed. A dangling host keeps
// routing (DESIGN §8: stored links must not break while the customer fixes DNS)
// and stops only when it is removed. Pending and verified hosts are not served:
// the customer has not finished setting them up, and a name that merely
// resolves to the edge must not reach a bot before ownership is proved. An
// instance whose agent has not reported an upstream cannot be proxied to, so
// it is not found either.
func (s *Service) Route(ctx context.Context, raw string) (Route, error) {
	if !s.Enabled() {
		return Route{}, nil
	}
	host, err := Normalize(raw)
	if err != nil {
		return Route{Host: raw}, nil
	}
	r, err := s.store.Routed(ctx, host, s.now())
	if err != nil {
		if isNotFound(err) {
			return Route{Host: host}, nil
		}
		return Route{}, err
	}
	served := r.Kind == KindDefault || r.State == StateActive || r.State == StateDangling
	if !served || r.Upstream == "" || !s.cfg.Products.Serves(r.Product) {
		return Route{Host: host}, nil
	}
	return Route{
		Found: true, Host: host, Instance: r.Instance, Server: r.Server,
		Upstream: r.Upstream, Canonical: PublicURL(r.CanonicalHost),
	}, nil
}

func isNotFound(err error) bool { return isErr(err, ErrNotFound) }

func isErr(err, target error) bool { return errors.Is(err, target) }
