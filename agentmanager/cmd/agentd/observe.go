package main

import (
	"log/slog"
	"net/http"
	"syscall"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/observe"
)

// serveObserve registers svc.v1.agent.<server>.observe. It has its own list of
// callers: whoever may look here may command nothing.
func serveObserve(conn *natsx.Conn, cfg config, engine observe.Engine, log *slog.Logger) error {
	obs := observe.New(observe.Config{
		Engine: engine, Server: cfg.ServerID, Auth: auth.New(cfg.ServiceHMACSecret, cfg.MonitorCallers...),
		Secrets: []string{cfg.ServiceHMACSecret, cfg.PlatformKey},
		Disk:    func() monitorv1.Disk { return diskOf(cfg.DataRoot) },
		Users:   observe.HealthUsers(&http.Client{}, observe.ProductHealthURL),
		Log:     log,
	})
	subject := monitorv1.ObserveSubject(cfg.ServerID)
	// A refused look is logged by the observer at Warn; nothing here logs the
	// request, which carries the caller's key.
	err := conn.QueueRespond(subject, monitorv1.ObserveQueue,
		handle(monitorv1.ObserveCommand, obs.Observe, func(monitorv1.ObserveRequest) string { return "" }, log))
	if err != nil {
		return err
	}
	log.Info("serving", "subject", subject, "queue", monitorv1.ObserveQueue)
	return nil
}

// diskOf is the size and free space of the file system holding path, zero
// when it cannot be read.
func diskOf(path string) monitorv1.Disk {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil || s.Bsize <= 0 {
		return monitorv1.Disk{}
	}
	mb := func(blocks uint64) int64 { return int64(blocks * uint64(s.Bsize) >> 20) } //nolint:gosec // block sizes are small and positive
	return monitorv1.Disk{TotalMB: mb(s.Blocks), FreeMB: mb(s.Bavail)}
}
