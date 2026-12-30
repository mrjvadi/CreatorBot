package run

import (
	"context"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/outgoing"
)

// Options says what a product needs from the process before its own wiring.
type Options struct {
	Version     string
	MemoryLimit int64 // bytes; 0 leaves the runtime alone
	Settings    any   // pointer the renter's PRODUCT_SETTINGS is decoded into
}

// Process is what Main hands to the product's wiring.
type Process struct {
	Log    *slog.Logger
	Inst   productv1.Instance
	Ctx    context.Context // ends on SIGTERM/SIGINT or Stop
	Stop   context.CancelFunc
	Health *Health
	Loops  *Loops

	closers []func()
}

// Cleanup registers a close func; they run last-in-first-out after the loops
// have stopped.
func (p *Process) Cleanup(f func()) { p.closers = append(p.closers, f) }

// Admin serves h on the instance's admin address, if it has one. A server that
// dies takes the process down with it.
func (p *Process) Admin(h http.Handler) {
	srv := NewServer(p.Inst.AdminAddr, h, 30*time.Second)
	p.Cleanup(Serve(p.Log, "admin", srv, p.Stop))
}

// Start runs f as a background loop until Ctx ends; an error it stops with is
// logged under what.
func (p *Process) Start(what string, f func(context.Context) error) {
	p.Loops.Go(func() {
		if err := f(p.Ctx); err != nil {
			p.Log.Error(what, "err", err)
		}
	})
}

// Ready marks the process healthy as long as ping succeeds.
func (p *Process) Ready(ping func(context.Context) error) {
	p.Health.Ready(ping)
	p.Log.Info("serving", "health", p.Inst.HealthAddr, "admin", p.Inst.AdminAddr)
}

func (p *Process) close() {
	for i := len(p.closers) - 1; i >= 0; i-- {
		p.closers[i]()
	}
}

// wait blocks until the process is told to stop, then stops it inside the
// platform's grace period.
func (p *Process) wait() int {
	<-p.Ctx.Done()
	p.Log.Info("stopping")
	p.Health.Stopping()
	if !p.Loops.Wait(StopGrace()) {
		p.Log.Warn("stopping before every loop finished")
	}
	return productv1.ExitOK
}

func begin(log *slog.Logger, o Options) (*Process, error) {
	LimitMemory(o.MemoryLimit)
	inst, err := LoadInstance(log, o.Version, o.Settings)
	if err != nil {
		return nil, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	p := &Process{Log: log, Inst: inst, Ctx: ctx, Stop: stop, Health: &Health{}, Loops: &Loops{}}
	p.Cleanup(stop)
	p.Cleanup(Serve(log, "health", NewServer(inst.HealthAddr, p.Health, 0), nil))
	return p, nil
}

// Main runs a product: it reads the instance, serves health, calls wire to
// build the rest, then waits for SIGTERM and stops inside the grace period. It
// returns the exit code; wire's error decides it (see Fail and Code).
func Main(log *slog.Logger, o Options, wire func(*Process) error) int {
	outgoing.UseTelegramProxy()
	p, err := begin(log, o)
	if err != nil {
		log.Error("start", "err", err)
		return Code(err)
	}
	defer p.close()
	if err := wire(p); err != nil {
		log.Error("start", "err", err)
		return Code(err)
	}
	return p.wait()
}

// Public serves h on the instance's PUBLIC address (PRODUCT_PUBLIC_ADDR), the
// one port the platform's edge proxies to the internet (edge DESIGN §۴). It is
// never the admin port. Without a public address nothing is served and false
// is returned, so a product turns its public surface off by not being given one.
func (p *Process) Public(h http.Handler) bool {
	if p.Inst.PublicAddr == "" {
		return false
	}
	srv := NewServer(p.Inst.PublicAddr, h, 30*time.Second)
	p.Cleanup(Serve(p.Log, "public", srv, p.Stop))
	return true
}
