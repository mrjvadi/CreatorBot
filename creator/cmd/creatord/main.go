// creatord is creator's daemon: the purchase saga's sweep loop, the fleet
// loops, and the svc.v1.creator.* API — one binary, so an operator has one
// thing to run and one log to read. Each loop is idempotent, so more than one
// replica is safe (the store's guards decide who wins).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/agentclient"
	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/fleet"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/rollout"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/tokenswap"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("creatord stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.PostgresDSN)
	if err != nil {
		return err
	}
	defer st.Close()
	if cfg.SettingsKey != nil {
		if _, err := st.WithSettingsKey(cfg.SettingsKey); err != nil {
			return err
		}
	} else {
		log.Warn("SETTINGS_KEY is not set: purchases that carry settings will be refused")
	}
	if len(cfg.OperatorUsers) == 0 {
		log.Warn("OPERATOR_USER_IDS is empty: nobody is alerted when an automatic fix fails (it still pauses), and no operator bot is updated first")
	}

	authorizer := auth.New(cfg.ServiceHMACSecret, cfg.Operators...).WithEdge(cfg.EdgeServices...)
	if !authorizer.Configured() {
		log.Error("SERVICE_HMAC_SECRET is not set: every request will be refused and no call to the wallet or the agents can be made")
	}
	log.Info("authorization", "policy", authorizer.Describe())
	ownKey := auth.ComputeServiceKey(cfg.ServiceHMACSecret, cfg.ServiceID)

	conn, err := natsx.Connect(cfg.NATSURL, "creatord/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()

	wallet, err := payclient.New(conn, cfg.ServiceID, ownKey)
	if err != nil {
		return err
	}
	agents, err := agentclient.New(conn, cfg.ServiceID, ownKey)
	if err != nil {
		return err
	}
	now := func() time.Time { return time.Now().UTC() }

	// The bots' domain and the edge servers are the operator's to change, so
	// everything asks the registry what they are now.
	requestsOut, err := newOutgoing(st, cfg, agents, now, log)
	if err != nil {
		return err
	}
	fleetEdges, err := newEdges(ctx, st, cfg, conn, requestsOut, now, log)
	if err != nil {
		return err
	}

	runner, err := saga.New(st, wallet, agents, now, saga.Config{
		Revenue: cfg.Revenue, StuckAfter: cfg.StuckAfter, MaxSilence: cfg.MaxSilence,
		Region: cfg.Region, MemoryMB: cfg.MemoryMB,
		BotsDomainNow: func() string { return fleetEdges.Zone().BotsDomain }, DomainSalt: cfg.DomainSalt, DomainProducts: cfg.DomainProducts,
		Egress: requestsOut.ForProvision,
	}, log)
	if err != nil {
		return err
	}
	fl, err := fleet.New(st, agents, now, log)
	if err != nil {
		return err
	}
	svc, err := api.New(st, runner, wallet, authorizer, now, api.Config{Treasury: cfg.Treasury, MaxSilence: cfg.MaxSilence, VersionChangesPerDay: cfg.VersionChangesPerDay, TokenChangesPerDay: cfg.TokenChangesPerDay, Region: cfg.Region, MemoryMB: cfg.MemoryMB}, log)
	if err != nil {
		return err
	}

	domainSvc, err := domains.New(st,
		&domains.Checker{
			Resolvers:  domains.NewNetResolvers(cfg.DNSResolvers),
			EdgeTarget: cfg.EdgeTarget, EdgeIPs: cfg.EdgeIPs,
		},
		agents, now, domains.Config{
			BotsDomain: cfg.BotsDomain, EdgeTarget: cfg.EdgeTarget, PanelDomain: cfg.PanelDomain,
			EdgeIPs: cfg.EdgeIPs, Recheck: cfg.DomainRecheck, PendingRecheck: cfg.DomainPendingRecheck,
			DanglingGrace: cfg.DanglingGrace, PendingTTL: cfg.DomainPendingTTL, PerInstance: cfg.DomainsPerInstance,
			Salt: cfg.DomainSalt, Products: cfg.DomainProducts, Live: fleetEdges.Zone,
		}, log)
	if err != nil {
		return err
	}
	svc.WithDomains(domainSvc)
	svc.WithEdges(fleetEdges)
	svc.WithPackages(st, agents)
	if z := fleetEdges.Zone(); z.BotsDomain != "" {
		log.Info("custom domains on", "bots_domain", z.BotsDomain, "edge_target", z.EdgeTarget,
			"dns_resolvers", cfg.DNSResolvers, "edge_services", cfg.EdgeServices, "per_instance", cfg.DomainsPerInstance)
	} else {
		log.Warn("custom domains are off until the operator switches them on (the edge servers page)")
	}
	go loop(ctx, 15*time.Second, func(ctx context.Context) {
		if err := fleetEdges.Load(ctx); err != nil && ctx.Err() == nil {
			log.Error("edge settings not reloaded", "err", err)
		}
	})

	go loop(ctx, 10*time.Second, func(ctx context.Context) {
		if err := requestsOut.Tick(ctx); err != nil && ctx.Err() == nil {
			log.Error("requests out", "err", err)
		}
	})

	if err := serve(conn, svc, log); err != nil {
		return err
	}
	if err := serveSupport(conn, api.NewSupport(svc, st, agents, os.Getenv("TELEGRAM_API_BASE")), log); err != nil {
		return err
	}
	if err := conn.QueueRespond(agentv1.SubjHeartbeat, creatorv1.SubjQueue, func(ctx context.Context, body []byte) (any, error) {
		h, err := natsx.Decode[agentv1.Heartbeat](body)
		if err != nil {
			log.Warn("malformed heartbeat", "err", err)
			return nil, nil
		}
		if err := fl.Heartbeat(ctx, h); err != nil {
			log.Error("heartbeat not applied", "server", h.Server, "err", err)
		}
		return nil, nil
	}); err != nil {
		return err
	}

	if cfg.Ton.Enabled() {
		svc.WithTonWatching(true)
		if err := startTonWatcher(ctx, cfg.Ton, st, svc, log); err != nil {
			return err
		}
		if err := startTonReconciler(ctx, cfg.Ton, st, wallet, log); err != nil {
			return err
		}
	} else {
		log.Info("TON_DEPOSIT_ADDRESS is not set: top-ups are approved by an operator only")
	}

	go loop(ctx, cfg.SweepEvery, func(ctx context.Context) {
		if _, err := runner.Sweep(ctx, 100); err != nil {
			log.Error("sweep", "err", err)
		}
	})
	go loop(ctx, cfg.ReconcileEvery, func(ctx context.Context) {
		if n, err := fl.Reconcile(ctx, 100); err != nil {
			log.Error("reconcile", "err", err)
		} else if n > 0 {
			log.Info("reconciled", "torn_down", n)
		}
	})

	if cfg.RolloutEvery > 0 {
		runner, err := rollout.New(st, agents, now, rollout.Config{
			MaxSilence: cfg.MaxSilence, ItemResend: cfg.RolloutItemResend, ItemDeadline: cfg.RolloutItemDeadline,
			JobResend: cfg.RolloutJobResend, JobDeadline: cfg.RolloutJobDeadline,
			FixEvery: cfg.FixEvery, FixBatch: cfg.FixBatch, OperatorUsers: cfg.OperatorUsers,
		}, log)
		if err != nil {
			return err
		}
		go loop(ctx, cfg.RolloutEvery, func(ctx context.Context) {
			if err := runner.Tick(ctx); err != nil && ctx.Err() == nil {
				log.Error("rollout runner", "err", err)
			}
		})
	} else {
		log.Info("ROLLOUT_EVERY is 0: the rollout runner is off; no upgrade will start or finish")
	}

	if cfg.TokenSwapEvery > 0 {
		swaps, err := tokenswap.New(st, agents, now, tokenswap.Config{}, log)
		if err != nil {
			return err
		}
		go loop(ctx, cfg.TokenSwapEvery, func(ctx context.Context) {
			if err := swaps.Tick(ctx); err != nil && ctx.Err() == nil {
				log.Error("token swap runner", "err", err)
			}
		})
	} else {
		log.Info("TOKEN_SWAP_EVERY is 0: the token swap runner is off; no bot token change will start or finish")
	}

	go loop(ctx, time.Minute, func(ctx context.Context) {
		if _, err := domainSvc.Backfill(ctx); err != nil && ctx.Err() == nil {
			log.Error("default address backfill", "err", err)
		}
		if n, err := domainSvc.Recheck(ctx, 100); err != nil {
			log.Error("domain recheck", "err", err)
		} else if n > 0 {
			log.Info("domains rechecked", "count", n)
		}
	})
	go loop(ctx, cfg.SweepEvery, func(ctx context.Context) {
		if _, err := domainSvc.PushReconfigures(ctx, 100); err != nil {
			log.Error("reconfigure push", "err", err)
		}
	})

	if err := startExpiryNotices(ctx, cfg, conn, st, wallet, now, log); err != nil {
		return err
	}

	identity := servicev1.Identity{Name: "creator", Version: version, Instance: cfg.Instance}
	if err := identity.Validate(); err != nil {
		return err
	}
	srv := &http.Server{Addr: cfg.HealthAddr, Handler: newHealth(identity, st, conn), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()

	log.Info("creatord listening", "version", version, "instance", cfg.Instance,
		"nats", cfg.NATSURL, "health", cfg.HealthAddr, "subjects", creatorv1.Service)
	<-ctx.Done()
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	return nil
}

// loop runs fn every d until ctx ends, once right away.
func loop(ctx context.Context, d time.Duration, fn func(context.Context)) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		fn(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
