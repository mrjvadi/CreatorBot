// agentd is agentmanager's daemon: it runs product containers on this
// server when creator asks (svc.v1.agent.<server>.*), supervises them, and
// publishes a heartbeat about itself and every instance it holds. It keeps no
// database; the container engine and the tombstone directory are its memory
// (DESIGN.md §5).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/netguard"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/docker"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("agentd stopped", "err", err)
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

	authorizer := auth.New(cfg.ServiceHMACSecret, cfg.AllowedCallers...)
	if !authorizer.Configured() {
		log.Error("SERVICE_HMAC_SECRET is not set: every command will be refused")
	}
	log.Info("authorization", "policy", authorizer.Describe())

	engine, err := docker.New(cfg.DockerHost)
	if err != nil {
		return err
	}
	ag, err := agent.New(cfg.agentConfig(), agent.Deps{Runtime: engine, Auth: authorizer, Logger: log})
	if err != nil {
		return err
	}
	defer ag.Close()

	conn, err := natsx.Connect(cfg.NATSURL, "agentd/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	closeConn := func() { conn.Close() }
	defer func() {
		if closeConn != nil {
			closeConn()
		}
	}()

	if err := serve(conn, ag, cfg.ServerID, log); err != nil {
		return err
	}
	if err := serveObserve(conn, cfg, engine, log); err != nil {
		return err
	}
	// SIGHUP re-reads ALLOWED_IMAGES_FILE, so a new version's digest is
	// allowed without restarting the agent.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go reloadOnSignal(ctx, hup, func() error { return reloadImages(cfg, ag, log) }, log)
	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		tickLoop(ctx, ag, conn, cfg.TickEvery, log)
	}()

	identity := servicev1.Identity{Name: "agentmanager", Version: version, Instance: cfg.Instance}
	if err := identity.Validate(); err != nil {
		return err
	}
	srv := &http.Server{Addr: cfg.HealthAddr, Handler: newHealth(identity, engine, conn), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := serveHealth(srv, cfg.RestrictedSubnet); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()

	log.Info("agentd listening", "version", version, "instance", cfg.Instance,
		"server", cfg.ServerID, "region", cfg.Region, "capacity", cfg.Capacity,
		"allowed_images", len(cfg.AllowedImages), "network", cfg.Network, "data_root", cfg.DataRoot,
		"docker", cfg.dockerScheme(), "health", cfg.HealthAddr)
	<-ctx.Done()
	log.Info("shutting down")

	// Stop taking commands first (drain), then let background work finish,
	// then stop answering health.
	<-tickDone
	closeConn()
	closeConn = nil
	ag.Close()
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	return nil
}

// agentConfig maps the environment onto the agent's own settings.
func (c config) agentConfig() agent.Config {
	return agent.Config{
		ServerID: c.ServerID, Region: c.Region, Capacity: int(c.Capacity), Draining: c.Draining,
		AllowedImages: c.AllowedImages, DataRoot: c.DataRoot, EnvDir: c.EnvDir, Network: c.Network, RestrictedNetwork: c.RestrictedNetwork,
		User: c.ProductUser, PlatformKey: c.PlatformKey,
		DefaultMemoryMB: c.DefaultMemoryMB, MaxMemoryMB: c.MaxMemoryMB, MemoryBudgetMB: c.MemoryBudgetMB,
		CPUs: c.CPUs, PidsLimit: c.PidsLimit, MaxRestarts: int(c.MaxRestarts),
		StartupGrace: c.StartupGrace, HealthProbe: c.HealthProbe, ChownData: c.ChownData,
		TickEvery: c.TickEvery, RestartBackoff: c.RestartBackoff, MaxRestartBackoff: c.MaxRestartBackoff,
		ProbeTimeout:   c.ProbeTimeout,
		UpgradeMonitor: c.UpgradeMonitor, UpgradeStable: c.UpgradeStable,
		UpgradeProbeEvery: c.UpgradeProbeEvery, UpgradeRollbackWait: c.UpgradeRollbackWait,
		JobRetention: c.JobRetention,
	}
}

// reloadImages re-reads the image whitelist and gives it to the agent. On any
// error the agent keeps the list it has.
func reloadImages(cfg config, ag *agent.Agent, log *slog.Logger) error {
	refs, err := cfg.loadAllowedImages()
	if err != nil {
		return err
	}
	if err := ag.SetAllowedImages(refs); err != nil {
		return err
	}
	log.Info("allowed images reloaded", "count", len(refs), "from_file", cfg.AllowedImagesFile != "")
	return nil
}

// reloadOnSignal runs reload for every value on ch until ctx ends. A failed
// reload is logged and changes nothing.
func reloadOnSignal(ctx context.Context, ch <-chan os.Signal, reload func() error, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			if err := reload(); err != nil {
				log.Error("reload failed; keeping the current allowed images", "err", err)
			}
		}
	}
}

// serveHealth listens on the health address, closed to the restricted network.
func serveHealth(srv *http.Server, restricted string) error {
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	if ln, err = netguard.RefuseOn(ln, restricted); err != nil {
		return err
	}
	return srv.Serve(ln)
}
