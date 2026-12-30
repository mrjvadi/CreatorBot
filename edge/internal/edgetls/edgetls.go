// Package edgetls wires CertMagic for edged (DESIGN §۴, §۶):
//
//   - on-demand certificates for customers' hosts, only when creator says yes;
//   - one wildcard certificate for *.<BOTS_DOMAIN> by DNS-01 on Cloudflare,
//     managed eagerly and kept apart so the DNS-01 solver is never tried on a
//     customer's host (it would fail and burn Let's Encrypt's failed-validation
//     quota).
package edgetls

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/cloudflare"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/mrjvadi/edge/internal/localca"
)

// Modes of ACME_MODE.
const (
	ModeProduction = "production"
	ModeStaging    = "staging"
	ModeLocal      = "local"
)

// DecisionTimeout bounds one edge.allow question during a handshake.
const DecisionTimeout = 3 * time.Second

// Options configure New.
type Options struct {
	CertDir string
	// Storage, when set, keeps certificates somewhere shared instead of in
	// CertDir (which then only holds the local test CA).
	Storage    certmagic.Storage
	Mode       string
	Email      string
	CA         string // optional ACME directory override (a Pebble, say)
	BotsDomain string
	CFToken    string
	Lookup     Allower
	Log        *slog.Logger
}

// Allower answers whether a certificate may be obtained for a name.
type Allower interface {
	Allow(ctx context.Context, host string) (bool, error)
}

// Edge is the TLS side of edged.
type Edge struct {
	// Config issues on demand for customer hosts.
	Config *certmagic.Config
	// Wildcard issues *.<BOTS_DOMAIN>; nil without BOTS_DOMAIN.
	Wildcard *certmagic.Config
	// ACME answers HTTP-01 challenges on :80.
	ACME *certmagic.ACMEIssuer
	// LocalCA is set in local mode only.
	LocalCA *localca.CA

	botsDomain string
	log        *slog.Logger
	// cache has no capacity limit (certmagic's default), so what Preload put
	// there stays.
	cache *certmagic.Cache
}

// New builds the CertMagic configs. It does not start managing the wildcard;
// call ManageWildcard.
func New(o Options) (*Edge, error) {
	if o.CertDir == "" {
		return nil, errors.New("edgetls: CertDir is required")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	e := &Edge{botsDomain: strings.ToLower(o.BotsDomain), log: o.Log}
	storage := o.Storage
	if storage == nil {
		storage = &certmagic.FileStorage{Path: o.CertDir}
	}

	var onDemandIssuer, wildcardIssuer certmagic.Issuer
	var wildcardCfg, cfg *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(c certmagic.Certificate) (*certmagic.Config, error) {
			for _, n := range c.Names {
				if strings.HasPrefix(n, "*.") && wildcardCfg != nil {
					return wildcardCfg, nil
				}
				if e.botsDomain != "" && n == e.botsDomain && wildcardCfg != nil {
					return wildcardCfg, nil
				}
			}
			return cfg, nil
		},
	})
	e.cache = cache
	zl := zapLogger(o.Log)
	tmpl := certmagic.Config{Storage: storage, Logger: zl}

	switch o.Mode {
	case ModeLocal:
		o.Log.Error("ACME_MODE=local: certificates come from a throwaway local CA. DEV AND TEST ONLY - NEVER USE THIS IN PRODUCTION",
			"ca_dir", filepath.Join(o.CertDir, "local-ca"))
		ca, err := localca.LoadOrCreate(filepath.Join(o.CertDir, "local-ca"))
		if err != nil {
			return nil, fmt.Errorf("edgetls: local CA: %w", err)
		}
		e.LocalCA = ca
		onDemandIssuer, wildcardIssuer = ca.Issuer(), ca.Issuer()
	case ModeProduction, ModeStaging:
		if o.Email == "" {
			return nil, errors.New("edgetls: ACME_EMAIL is required")
		}
	default:
		return nil, fmt.Errorf("edgetls: unknown ACME mode %q", o.Mode)
	}

	odTmpl := tmpl
	odTmpl.OnDemand = &certmagic.OnDemandConfig{DecisionFunc: e.decide(o.Lookup)}
	cfg = certmagic.New(cache, odTmpl)
	e.Config = cfg

	if o.Mode == ModeLocal {
		cfg.Issuers = []certmagic.Issuer{onDemandIssuer}
		// Never used for issuing; it only serves HTTP-01 tokens held in storage.
		e.ACME = certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{Agreed: true, Logger: zl})
	} else {
		caURL := certmagic.LetsEncryptProductionCA
		if o.Mode == ModeStaging {
			caURL = certmagic.LetsEncryptStagingCA
		}
		if o.CA != "" {
			caURL = o.CA
		}
		e.ACME = certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{CA: caURL, Email: o.Email, Agreed: true, Logger: zl})
		cfg.Issuers = []certmagic.Issuer{e.ACME}
	}

	if e.botsDomain != "" {
		wildcardCfg = certmagic.New(cache, tmpl) // no OnDemand: only the names we ask for
		if o.Mode == ModeLocal {
			wildcardCfg.Issuers = []certmagic.Issuer{wildcardIssuer}
		} else {
			caURL := certmagic.LetsEncryptProductionCA
			if o.Mode == ModeStaging {
				caURL = certmagic.LetsEncryptStagingCA
			}
			if o.CA != "" {
				caURL = o.CA
			}
			if o.CFToken == "" {
				return nil, errors.New("edgetls: CLOUDFLARE_API_TOKEN is required for the wildcard (DNS-01)")
			}
			dns := certmagic.ACMEIssuer{
				CA: caURL, Email: o.Email, Agreed: true, Logger: zl,
				DNS01Solver: &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
					DNSProvider: &cloudflare.Provider{APIToken: o.CFToken},
				}},
			}
			wildcardCfg.Issuers = []certmagic.Issuer{certmagic.NewACMEIssuer(wildcardCfg, dns)}
		}
		e.Wildcard = wildcardCfg
	}
	return e, nil
}

// zapLogger gives certmagic a JSON logger on stdout (like the rest of edged),
// at Info only when the service itself logs Info.
func zapLogger(l *slog.Logger) *zap.Logger {
	zc := zap.NewProductionConfig()
	zc.OutputPaths, zc.ErrorOutputPaths = []string{"stdout"}, []string{"stdout"}
	zc.Level = zap.NewAtomicLevelAt(zap.WarnLevel)
	if l.Enabled(context.Background(), slog.LevelInfo) {
		zc.Level = zap.NewAtomicLevelAt(zap.InfoLevel)
	}
	zc.EncoderConfig.TimeKey = "time"
	zc.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	zl, err := zc.Build()
	if err != nil {
		return zap.NewNop()
	}
	return zl.Named("certmagic")
}

// decide is certmagic's OnDemand.DecisionFunc: ask creator, and say yes only
// on an explicit yes. Names under BOTS_DOMAIN are never issued on demand: the
// wildcard covers them (or, until it exists, they wait).
func (e *Edge) decide(l Allower) func(context.Context, string) error {
	return func(ctx context.Context, name string) error {
		name = strings.ToLower(strings.TrimSuffix(name, "."))
		if e.botsDomain != "" && (name == e.botsDomain || strings.HasSuffix(name, "."+e.botsDomain)) {
			e.log.Warn("certificate denied: name is under the bots domain and is served by the wildcard", "host", name)
			return errors.New("covered by the wildcard certificate")
		}
		ctx, cancel := context.WithTimeout(ctx, DecisionTimeout)
		defer cancel()
		ok, err := l.Allow(ctx, name)
		if err != nil {
			e.log.Warn("certificate denied: creator could not be asked", "host", name, "err", err)
			return fmt.Errorf("allow check failed: %w", err)
		}
		if !ok {
			e.log.Warn("certificate denied", "host", name)
			return errors.New("not allowed")
		}
		return nil
	}
}

// ManageWildcard obtains (or loads) *.<BOTS_DOMAIN> and <BOTS_DOMAIN>. In
// local mode it blocks until they are ready; with ACME it runs in the
// background and the cert appears when DNS-01 completes.
func (e *Edge) ManageWildcard(ctx context.Context) error {
	if e.Wildcard == nil {
		return nil
	}
	names := []string{"*." + e.botsDomain, e.botsDomain}
	if e.LocalCA != nil {
		return e.Wildcard.ManageSync(ctx, names)
	}
	return e.Wildcard.ManageAsync(ctx, names)
}

// Preload puts host's certificate from storage into memory, in place of an
// older one. It only reads: a name with no certificate is an error and nothing
// is asked of the certificate authority.
func (e *Edge) Preload(ctx context.Context, host string) error {
	cert, err := e.Config.CacheManagedCertificate(ctx, host)
	if err != nil {
		return err
	}
	var older []string
	for _, c := range e.cache.AllMatchingCertificates(host) {
		if c.Hash() != cert.Hash() {
			older = append(older, c.Hash())
		}
	}
	e.cache.Remove(older)
	return nil
}

// TLSConfig is the :443 server config.
func (e *Edge) TLSConfig() *tls.Config {
	c := e.Config.TLSConfig()
	c.MinVersion = tls.VersionTLS12
	return c
}

// HTTPHandler wraps next so ACME HTTP-01 challenges are answered first.
func (e *Edge) HTTPHandler(next http.Handler) http.Handler {
	return e.ACME.HTTPChallengeHandler(next)
}
