package outgoing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// Bot is one instance this may concern: of a restricted product and not
// removed, or still tied to an edge.
type Bot struct {
	Instance, Product, Version, Server string
	Running, Removed                   bool
	Host                               string // its canonical public host, "" for none
	Egress                             string // the mark the agent reports
	Tied                               bool
	Edge                               string
	Stay                               bool
}

// Store is what this needs of storage.
type Store interface {
	RequestsOutOn(ctx context.Context) (bool, error)
	OutgoingEdges(ctx context.Context) ([]Edge, error)
	OutgoingBots(ctx context.Context, products []string) ([]Bot, error)
	// Tie records the edge of an instance ("" for none yet), keeping its
	// other choices.
	TieNew(ctx context.Context, instance, edge string) error
	DropStrayTies(ctx context.Context, olderThan time.Time) error
	Tie(ctx context.Context, instance, edge string) error
	Untie(ctx context.Context, instance string) error
}

// Agents changes a running instance.
type Agents interface {
	ReconfigureEgress(ctx context.Context, key, server, instance, publicURL string, e agentv1.Egress) error
}

// Config is the platform's side of the two proxies. Without a key and a
// minimum version nothing can be restricted.
type Config struct {
	Key []byte
	// ProxyURL and TelegramURL are where an instance on the restricted
	// network finds the proxies.
	ProxyURL, TelegramURL string
	Products              []string
	// MinVersion is the first release that knows the proxies.
	MinVersion string
	PublicURL  func(host string) string
	Now        func() time.Time
}

// resendAfter is how long a change is left to show in the agent's reports
// before it is sent again.
const resendAfter = 2 * time.Minute

// Service decides and reconciles.
type Service struct {
	store  Store
	agents Agents
	cfg    Config
	log    *slog.Logger

	mu   sync.Mutex
	sent map[string]time.Time
}

// New builds the service.
func New(s Store, agents Agents, cfg Config, log *slog.Logger) (*Service, error) {
	if s == nil || agents == nil || cfg.Now == nil || cfg.PublicURL == nil {
		return nil, errors.New("outgoing: a store, the agents, a clock and the public address rule are required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, agents: agents, cfg: cfg, log: log, sent: map[string]time.Time{}}, nil
}

// Ready says whether the platform is configured to restrict anything.
func (s *Service) Ready() bool {
	return len(s.cfg.Key) >= 32 && s.cfg.ProxyURL != "" && s.cfg.TelegramURL != "" && s.cfg.MinVersion != ""
}

// Healthy reports whether some edge can take requests now.
func (s *Service) Healthy(ctx context.Context) (bool, error) {
	edges, err := s.store.OutgoingEdges(ctx)
	if err != nil {
		return false, err
	}
	now := s.cfg.Now()
	return slices.ContainsFunc(edges, func(e Edge) bool { return e.healthy(now) }), nil
}

func (s *Service) concerns(product string) bool { return slices.Contains(s.cfg.Products, product) }

// wanted says whether a bot of this release is to go through an edge.
func (s *Service) wanted(on bool, product, version string) bool {
	return on && s.Ready() && s.concerns(product) && AtLeast(version, s.cfg.MinVersion)
}

func (s *Service) egress(instance string) (agentv1.Egress, error) {
	u, err := url.Parse(s.cfg.ProxyURL)
	if err != nil || u.Host == "" {
		return agentv1.Egress{}, fmt.Errorf("outgoing: the proxy address is not a URL")
	}
	u.User = url.UserPassword(instance, productv1.OutgoingPassword(s.cfg.Key, instance))
	return agentv1.Egress{Restricted: true, ProxyURL: u.String(), TelegramProxyURL: s.cfg.TelegramURL}, nil
}

func load(bots []Bot) map[string]int {
	out := map[string]int{}
	for _, b := range bots {
		if b.Tied && b.Edge != "" && !b.Removed {
			out[b.Edge]++
		}
	}
	return out
}

// ForProvision is the egress a new instance starts with: nil for a direct one.
// An instance that must be restricted and cannot be tied is an error, so it is
// never started direct.
func (s *Service) ForProvision(ctx context.Context, instance, product, version string) (*agentv1.Egress, error) {
	on, err := s.store.RequestsOutOn(ctx)
	if err != nil {
		return nil, err
	}
	if !s.wanted(on, product, version) {
		return nil, nil
	}
	edges, err := s.store.OutgoingEdges(ctx)
	if err != nil {
		return nil, err
	}
	bots, err := s.store.OutgoingBots(ctx, s.cfg.Products)
	if err != nil {
		return nil, err
	}
	// A resent request keeps the edge it was given.
	if err := s.store.TieNew(ctx, instance, Choose(edges, load(bots), s.cfg.Now())); err != nil {
		return nil, err
	}
	e, err := s.egress(instance)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// Counts is what the operator's page shows.
func (s *Service) Counts(ctx context.Context) (creatorv1.EdgeOutgoing, error) {
	var out creatorv1.EdgeOutgoing
	on, err := s.store.RequestsOutOn(ctx)
	if err != nil {
		return out, err
	}
	bots, err := s.store.OutgoingBots(ctx, s.cfg.Products)
	if err != nil {
		return out, err
	}
	for _, b := range bots {
		if b.Removed {
			continue
		}
		want, err := s.mark(on, b)
		if err != nil {
			return out, err
		}
		switch {
		case want != b.Egress:
			out.Pending++
		case want != "":
			out.Through++
		case on && s.concerns(b.Product):
			out.TooOld++
		}
	}
	return out, nil
}

// mark is the egress the bot's container should have.
func (s *Service) mark(on bool, b Bot) (string, error) {
	if !s.wanted(on, b.Product, b.Version) {
		return "", nil
	}
	e, err := s.egress(b.Instance)
	return e.Mark(), err
}
