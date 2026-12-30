// Package edges is the registry of edge servers and the domain settings the
// operator keeps on the panel (edge/SPEC-FLEET.md): which edges there are,
// what state each is in, the command that sets one up, and the DNS records
// that must exist beside what the world sees.
package edges

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/domains"
)

// Settings are the domain settings.
type Settings struct {
	BaseDomain string
	DomainsOn  bool
	Image      string
	ACMEEmail  string
	MainKey    string
	// RequestsOutOn is the switch of "Requests out".
	RequestsOutOn bool
	// MainKeyChanged is when a recorded main key was replaced by another.
	MainKeyChanged time.Time
}

// Edge is one edge server as stored.
type Edge struct {
	ID, Name, Place, Address, PublicKey string
	Port                                int
	Paused, Draining, SubIn             bool
	RequestsOut                         bool
	Version                             string
	RTTMs                               int
	LastSeen, Joined, Created           time.Time
	SubRequests, SubBytes               int64 // today
	PanelRequests                       int64
	EgressIP                            string
	Bots                                int
	KeyChanged                          time.Time
}

// Outgoing is what the registry needs of the requests-out side.
type Outgoing interface {
	// Ready says the platform is configured to send requests out.
	Ready() bool
	// Healthy reports whether some edge can take them now.
	Healthy(ctx context.Context) (bool, error)
	Counts(ctx context.Context) (creatorv1.EdgeOutgoing, error)
}

// Status is what edged saw of one edge.
type Status = creatorv1.EdgeStatus

// ErrTaken: a live edge already has the name, address or key.
var ErrTaken = errors.New("edges: already in use")

// ErrNotFound is the store's "no such edge".
var ErrNotFound = domains.ErrNotFound

// Store is what the registry needs of storage.
type Store interface {
	EdgeSettings(ctx context.Context, seed Settings) (Settings, error)
	SaveEdgeSettings(ctx context.Context, s Settings) error
	SaveMainKey(ctx context.Context, key string) (bool, error)
	Edges(ctx context.Context, day time.Time) ([]Edge, error)
	AddEdge(ctx context.Context, name, place, address string, at time.Time) (string, error)
	SaveEdge(ctx context.Context, e Edge) error
	RemoveEdge(ctx context.Context, id string, at time.Time) error
	ReportEdge(ctx context.Context, s Status, at time.Time) error
	AddressedBots(ctx context.Context) (int, error)
	Exits(ctx context.Context) ([]creatorv1.EdgeExit, error)
	SetStay(ctx context.Context, instance string, stay bool) error
	// WithoutExit counts live bots tied to no edge that can take their
	// requests: one not heard since, paused or with requests out off.
	WithoutExit(ctx context.Context, heardSince time.Time) (int, error)
}

// Config is what the registry needs that is not in storage.
type Config struct {
	// Seed fills the settings the first time (the environment).
	Seed Settings
	// EdgeTarget and EdgeIPs come from the environment and are added to what
	// the registry knows; EdgeTarget holds only for the seeded base domain.
	EdgeTarget  string
	EdgeIPs     []string
	PanelDomain string
	Resolvers   []domains.Resolver
	// Changed tells edged to ask for the list again.
	Changed func()
	Now     func() time.Time
	// Outgoing is nil when requests cannot be sent out through edges.
	Outgoing Outgoing
}

const (
	// silentAfter is how long without a report before an edge is shown as not
	// answering; edged reports every 10 seconds.
	silentAfter     = 45 * time.Second
	connectingFor   = 90 * time.Second
	recordsCachedOn = 30 * time.Second
)

// Service is the registry.
type Service struct {
	store Store
	cfg   Config
	log   *slog.Logger

	mu       sync.RWMutex
	settings Settings
	addrs    []string

	dns dnsCache

	certMu sync.Mutex
	// inboxes is each edge's last count of kept payment calls, by edge.
	inboxes map[string]creatorv1.EdgeInbox
	cert    creatorv1.EdgeCertificate
}

// New builds the registry; call Load before use.
func New(s Store, cfg Config, log *slog.Logger) (*Service, error) {
	if s == nil || cfg.Now == nil {
		return nil, fmt.Errorf("edges: a store and a clock are required")
	}
	if cfg.Changed == nil {
		cfg.Changed = func() {}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, cfg: cfg, log: log}, nil
}

// Load reads the settings and the edges' addresses again: at start, on a timer
// (another replica may have written) and after every change.
func (s *Service) Load(ctx context.Context) error {
	set, err := s.store.EdgeSettings(ctx, s.cfg.Seed)
	if err != nil {
		return err
	}
	list, err := s.store.Edges(ctx, s.cfg.Now())
	if err != nil {
		return err
	}
	addrs := slices.Clone(s.cfg.EdgeIPs)
	for _, e := range list {
		if !e.Joined.IsZero() {
			addrs = append(addrs, e.Address)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings, s.addrs = set, addrs
	return nil
}

func (s *Service) current() (Settings, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings, s.addrs
}

// Zone is what the domain service and the saga work with: empty when domains
// are switched off.
func (s *Service) Zone() domains.Zone {
	set, addrs := s.current()
	if !set.DomainsOn || set.BaseDomain == "" {
		return domains.Zone{}
	}
	target := "edge." + set.BaseDomain
	if s.cfg.EdgeTarget != "" && set.BaseDomain == s.cfg.Seed.BaseDomain {
		target = s.cfg.EdgeTarget
	}
	return domains.Zone{BotsDomain: set.BaseDomain, EdgeTarget: target, EdgeIPs: addrs}
}

// changed reloads and tells edged.
func (s *Service) changed(ctx context.Context) {
	if err := s.Load(ctx); err != nil {
		s.log.Error("edge settings not reloaded", "err", err)
	}
	s.dns.drop()
	s.cfg.Changed()
}

func refuse(reason, format string, args ...any) error {
	return &domains.Refusal{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

func storeErr(err error) error {
	switch {
	case errors.Is(err, ErrTaken):
		return refuse(creatorv1.ReasonEdgeTaken, "an edge with this name, address or key exists")
	case errors.Is(err, ErrNotFound):
		return &domains.Refusal{Reason: domains.ReasonUnknownHost, Message: "no such edge", NotFound: true}
	}
	return err
}

func (s *Service) find(ctx context.Context, id string) (Edge, error) {
	list, err := s.store.Edges(ctx, s.cfg.Now())
	if err != nil {
		return Edge{}, err
	}
	for _, e := range list {
		if e.ID == id {
			return e, nil
		}
	}
	return Edge{}, storeErr(ErrNotFound)
}

func label(what, v string, min, max int) (string, error) {
	v = strings.TrimSpace(v)
	if n := utf8.RuneCountInString(v); n < min || n > max || strings.ContainsAny(v, "\n\r\t") {
		return "", refuse(creatorv1.ReasonEdgeInvalid, "%s must be %d to %d characters", what, min, max)
	}
	return v, nil
}

func address(v string) (string, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(v))
	if err != nil || a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() || a.Zone() != "" {
		return "", refuse(creatorv1.ReasonEdgeInvalid, "the address must be the server's public IP address")
	}
	return a.Unmap().String(), nil
}

func validKey(v string) bool {
	b, err := base64.StdEncoding.DecodeString(v)
	return err == nil && len(b) == 32
}

// Add records a new edge, waiting for its join code.
func (s *Service) Add(ctx context.Context, name, place, addr string) (creatorv1.EdgeServer, error) {
	name, err := label("the name", name, 1, 40)
	if err != nil {
		return creatorv1.EdgeServer{}, err
	}
	if place, err = label("the place", place, 0, 60); err != nil {
		return creatorv1.EdgeServer{}, err
	}
	if addr, err = address(addr); err != nil {
		return creatorv1.EdgeServer{}, err
	}
	id, err := s.store.AddEdge(ctx, name, place, addr, s.cfg.Now())
	if err != nil {
		return creatorv1.EdgeServer{}, storeErr(err)
	}
	s.log.Info("edge added", "edge", id, "name", name, "address", addr)
	s.changed(ctx)
	return s.one(ctx, id)
}

// Join stores the key and port the edge printed.
func (s *Service) Join(ctx context.Context, id, code string) (creatorv1.EdgeServer, error) {
	key, port, err := creatorv1.JoinCode(code)
	n, nerr := strconv.Atoi(port)
	if err != nil || nerr != nil || n < 1 || n > 65535 || !validKey(key) {
		return creatorv1.EdgeServer{}, refuse(creatorv1.ReasonEdgeJoinCode, "this is not a join code; copy the whole line the server printed")
	}
	e, err := s.find(ctx, id)
	if err != nil {
		return creatorv1.EdgeServer{}, err
	}
	e.PublicKey, e.Port, e.Joined = key, n, s.cfg.Now()
	if err := s.store.SaveEdge(ctx, e); err != nil {
		return creatorv1.EdgeServer{}, storeErr(err)
	}
	s.log.Info("edge joined", "edge", id, "public_key", key)
	s.changed(ctx)
	return s.one(ctx, id)
}

// Update changes what the request carries.
func (s *Service) Update(ctx context.Context, r creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error) {
	e, err := s.find(ctx, r.ID)
	if err != nil {
		return creatorv1.EdgeServer{}, err
	}
	if r.Name != nil {
		if e.Name, err = label("the name", *r.Name, 1, 40); err != nil {
			return creatorv1.EdgeServer{}, err
		}
	}
	if r.Place != nil {
		if e.Place, err = label("the place", *r.Place, 0, 60); err != nil {
			return creatorv1.EdgeServer{}, err
		}
	}
	if r.EgressIP != nil {
		if v := strings.TrimSpace(*r.EgressIP); v == "" {
			e.EgressIP = ""
		} else if e.EgressIP, err = address(v); err != nil {
			return creatorv1.EdgeServer{}, err
		}
	}
	for _, f := range []struct {
		from *bool
		to   *bool
	}{{r.Paused, &e.Paused}, {r.Draining, &e.Draining}, {r.SubIn, &e.SubIn}, {r.RequestsOut, &e.RequestsOut}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if err := s.store.SaveEdge(ctx, e); err != nil {
		return creatorv1.EdgeServer{}, storeErr(err)
	}
	s.log.Info("edge changed", "edge", e.ID, "paused", e.Paused, "draining", e.Draining, "sub_in", e.SubIn, "requests_out", e.RequestsOut)
	s.changed(ctx)
	return s.one(ctx, e.ID)
}

// Remove ends an edge that is drained, or one the operator confirmed.
func (s *Service) Remove(ctx context.Context, id string, confirm bool) (creatorv1.EdgeServer, error) {
	e, err := s.find(ctx, id)
	if err != nil {
		return creatorv1.EdgeServer{}, err
	}
	// An edge that never joined serves nothing.
	if !e.Draining && !confirm && !e.Joined.IsZero() {
		return creatorv1.EdgeServer{}, refuse(creatorv1.ReasonEdgeNotDrained, "drain the edge first, or confirm removing it as it is")
	}
	if err := s.store.RemoveEdge(ctx, id, s.cfg.Now()); err != nil {
		return creatorv1.EdgeServer{}, storeErr(err)
	}
	s.log.Info("edge removed", "edge", id, "drained", e.Draining)
	s.changed(ctx)
	set, _ := s.current()
	return s.view(e, set, s.cfg.Now()), nil
}

var (
	imageRef = regexp.MustCompile(`^([a-z0-9][a-z0-9._/:-]{0,128}@)?sha256:[0-9a-f]{64}$`)
	emailRe  = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,}$`)
)

// baseDomain checks a new base domain: a public name that shares nothing with
// the panel's.
func (s *Service) baseDomain(raw string) (string, error) {
	h, err := domains.Normalize(raw)
	if err == nil {
		err = domains.Policy{}.Check(h)
	}
	if p := s.cfg.PanelDomain; err == nil && p != "" &&
		(h == p || strings.HasSuffix(h, "."+p) || strings.HasSuffix(p, "."+h)) {
		err = errors.New("panel")
	}
	if err != nil {
		return "", refuse(creatorv1.ReasonBaseDomain, "this cannot be the bots' domain: use a public domain apart from the panel's")
	}
	return h, nil
}

// SaveSettings changes the domain settings.
func (s *Service) SaveSettings(ctx context.Context, r creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error) {
	if err := s.Load(ctx); err != nil {
		return creatorv1.EdgeSettings{}, err
	}
	old, _ := s.current()
	next := old
	if r.BaseDomain != nil && strings.TrimSpace(*r.BaseDomain) != "" {
		h, err := s.baseDomain(*r.BaseDomain)
		if err != nil {
			return creatorv1.EdgeSettings{}, err
		}
		next.BaseDomain = h
	}
	if r.DomainsOn != nil {
		next.DomainsOn = *r.DomainsOn
	}
	if next.DomainsOn && next.BaseDomain == "" {
		return creatorv1.EdgeSettings{}, refuse(creatorv1.ReasonEdgeNotReady, "set the bots' domain first")
	}
	if r.Image != nil {
		v := strings.TrimSpace(*r.Image)
		if v != "" && !imageRef.MatchString(v) {
			return creatorv1.EdgeSettings{}, refuse(creatorv1.ReasonEdgeInvalid, "the image must be pinned: name@sha256:<digest> or the loaded image id sha256:<id>")
		}
		next.Image = v
	}
	if r.ACMEEmail != nil {
		v := strings.TrimSpace(*r.ACMEEmail)
		if v != "" && !emailRe.MatchString(v) {
			return creatorv1.EdgeSettings{}, refuse(creatorv1.ReasonEdgeInvalid, "that is not an email address")
		}
		next.ACMEEmail = v
	}
	if r.RequestsOutOn != nil {
		if *r.RequestsOutOn && !old.RequestsOutOn {
			if err := s.canSendOut(ctx); err != nil {
				return creatorv1.EdgeSettings{}, err
			}
		}
		next.RequestsOutOn = *r.RequestsOutOn
	}
	breaks := old.DomainsOn && (!next.DomainsOn || next.BaseDomain != old.BaseDomain)
	if breaks && !r.Confirm {
		n, err := s.store.AddressedBots(ctx)
		if err != nil {
			return creatorv1.EdgeSettings{}, err
		}
		if n > 0 {
			return creatorv1.EdgeSettings{}, refuse(creatorv1.ReasonEdgeConfirmBase, "%d bots have addresses that would stop working", n)
		}
	}
	if err := s.store.SaveEdgeSettings(ctx, next); err != nil {
		return creatorv1.EdgeSettings{}, err
	}
	s.log.Info("domain settings changed", "base_domain", next.BaseDomain, "domains_on", next.DomainsOn, "image", next.Image, "requests_out_on", next.RequestsOutOn)
	s.changed(ctx)
	return s.settingsView(next), nil
}

// canSendOut is what turning requests out on needs.
func (s *Service) canSendOut(ctx context.Context) error {
	if s.cfg.Outgoing == nil || !s.cfg.Outgoing.Ready() {
		return refuse(creatorv1.ReasonEdgeNotReady, "the platform is not configured to send requests out")
	}
	ok, err := s.cfg.Outgoing.Healthy(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return refuse(creatorv1.ReasonEdgeNotReady, "no edge that takes requests is connected")
	}
	return nil
}

func (s *Service) settingsView(set Settings) creatorv1.EdgeSettings {
	return creatorv1.EdgeSettings{BaseDomain: set.BaseDomain, DomainsOn: set.DomainsOn, Image: set.Image,
		ACMEEmail: set.ACMEEmail, MainKey: set.MainKey,
		RequestsOutOn: set.RequestsOutOn, RequestsOutReady: s.cfg.Outgoing != nil && s.cfg.Outgoing.Ready()}
}

// state is what an edge is doing now.
func state(e Edge, now time.Time) string {
	switch {
	case e.Joined.IsZero():
		return creatorv1.EdgeWaiting
	case e.Paused:
		return creatorv1.EdgePaused
	case e.Draining:
		return creatorv1.EdgeDraining
	case !e.LastSeen.IsZero() && now.Sub(e.LastSeen) <= silentAfter:
		return creatorv1.EdgeConnected
	case e.LastSeen.IsZero() && now.Sub(e.Joined) <= connectingFor:
		return creatorv1.EdgeConnecting
	}
	return creatorv1.EdgeNotAnswering
}

func (s *Service) view(e Edge, set Settings, now time.Time) creatorv1.EdgeServer {
	return creatorv1.EdgeServer{
		ID: e.ID, Name: e.Name, Place: e.Place, Address: e.Address, State: state(e, now),
		SubIn: e.SubIn, RequestsOut: e.RequestsOut, Paused: e.Paused, Draining: e.Draining,
		Version: e.Version, RTTMs: e.RTTMs, LastSeen: e.LastSeen, Created: e.Created,
		SubRequests: e.SubRequests, SubBytes: e.SubBytes, PanelRequests: e.PanelRequests,
		EgressIP: e.EgressIP, Bots: e.Bots,
		Command: command(set),
		Inbox:   s.inbox(e.ID),
	}
}

func (s *Service) one(ctx context.Context, id string) (creatorv1.EdgeServer, error) {
	e, err := s.find(ctx, id)
	if err != nil {
		return creatorv1.EdgeServer{}, err
	}
	set, _ := s.current()
	return s.view(e, set, s.cfg.Now()), nil
}

// Fleet is the operator's page.
func (s *Service) Fleet(ctx context.Context) (creatorv1.EdgeFleet, error) {
	out := creatorv1.EdgeFleet{Items: []creatorv1.EdgeServer{}, Records: []creatorv1.DNSRecord{}}
	if err := s.Load(ctx); err != nil {
		return out, err
	}
	set, _ := s.current()
	now := s.cfg.Now()
	list, err := s.store.Edges(ctx, now)
	if err != nil {
		return out, err
	}
	for _, e := range list {
		out.Items = append(out.Items, s.view(e, set, now))
	}
	out.Settings = s.settingsView(set)
	if s.cfg.Outgoing != nil {
		if out.Outgoing, err = s.cfg.Outgoing.Counts(ctx); err != nil {
			return out, err
		}
	}
	if set.BaseDomain != "" {
		out.Records = s.records(ctx, set.BaseDomain, list, now)
	}
	out.Bots, err = s.store.AddressedBots(ctx)
	return out, err
}

// Nodes is what edged is to dial. It also records the main server's public
// key, which the command for a new edge carries.
func (s *Service) Nodes(ctx context.Context, mainKey string) (creatorv1.EdgeNodes, error) {
	out := creatorv1.EdgeNodes{Edges: []creatorv1.EdgeNode{}}
	if validKey(mainKey) {
		fresh, err := s.store.SaveMainKey(ctx, mainKey)
		if err != nil {
			return out, err
		}
		if fresh {
			if err := s.Load(ctx); err != nil {
				return out, err
			}
		}
	}
	list, err := s.store.Edges(ctx, s.cfg.Now())
	if err != nil {
		return out, err
	}
	out.BotsDomain = s.Zone().BotsDomain
	if out.Exits, err = s.store.Exits(ctx); err != nil {
		return out, err
	}
	for _, e := range list {
		if !e.Joined.IsZero() {
			out.Edges = append(out.Edges, creatorv1.EdgeNode{ID: e.ID, Address: e.Address, Port: e.Port, PublicKey: e.PublicKey, Serve: e.SubIn && !e.Paused, Out: e.RequestsOut && !e.Paused})
		}
	}
	return out, nil
}

// Report records what edged saw.
func (s *Service) Report(ctx context.Context, list []Status) error {
	s.seenInboxes(list)
	for _, st := range list {
		if err := s.store.ReportEdge(ctx, st, s.cfg.Now()); err != nil {
			return err
		}
	}
	return nil
}

// Stay records whether an instance keeps its address when its edge is silent.
func (s *Service) Stay(ctx context.Context, instance string, stay bool) error {
	if err := s.store.SetStay(ctx, instance, stay); err != nil {
		return storeErr(err)
	}
	s.changed(ctx)
	return nil
}
