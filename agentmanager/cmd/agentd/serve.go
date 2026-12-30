package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/agent"
)

// serve registers svc.v1.agent.<server>.* for this server only: a command for
// another server finds no responder here, which is the point of addressing
// by server (agent/v1).
func serve(conn *natsx.Conn, ag *agent.Agent, server string, log *slog.Logger) error {
	registrations := []struct {
		subject string
		handler natsx.Handler
	}{
		{agentv1.Subject(server, agentv1.CmdProvision), handle(agentv1.CmdProvision, ag.Provision, func(r agentv1.ProvisionRequest) string { return r.Instance }, log)},
		{agentv1.Subject(server, agentv1.CmdTeardown), handle(agentv1.CmdTeardown, ag.Teardown, func(r agentv1.TeardownRequest) string { return r.Instance }, log)},
		{agentv1.Subject(server, agentv1.CmdReconfigure), handle(agentv1.CmdReconfigure, ag.Reconfigure, func(r agentv1.ReconfigureRequest) string { return r.Instance }, log)},
		{agentv1.Subject(server, agentv1.CmdUpgrade), handle(agentv1.CmdUpgrade, ag.Upgrade, func(r agentv1.UpgradeRequest) string { return r.Instance }, log)},
		{agentv1.Subject(server, agentv1.CmdJob), handle(agentv1.CmdJob, ag.Job, func(r agentv1.JobRequest) string { return r.Product }, log)},
		{agentv1.Subject(server, agentv1.CmdRestart), handle(agentv1.CmdRestart, ag.Restart, func(r agentv1.RestartRequest) string { return r.Instance }, log)},
		{agentv1.Subject(server, agentv1.CmdStatus), handle(agentv1.CmdStatus, ag.Status, func(r agentv1.StatusRequest) string { return r.Instance }, log)},
	}
	for _, r := range registrations {
		if err := conn.QueueRespond(r.subject, agentv1.SubjQueue, r.handler); err != nil {
			return err
		}
		log.Info("serving", "subject", r.subject, "queue", agentv1.SubjQueue)
	}
	return nil
}

// handle turns a typed handler into a transport handler: decode, call,
// encode in the errors/v1 envelope. A decode failure is answered, not
// dropped, so a caller does not sit until its timeout over a typo.
//
// Refused commands (invalid_argument, unauthenticated, permission_denied) are
// logged at Warn with the command and the instance id, which is not secret.
// The caller key, settings and env are never logged.
func handle[Req any, Res any](cmd string, fn func(context.Context, Req) (Res, error), instance func(Req) string, log *slog.Logger) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			we := errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")
			logRefused(log, cmd, "", we)
			return errorsv1.Fail[Res](we), nil
		}
		res, err := fn(ctx, req)
		if err != nil {
			we := toWireError(err, log)
			logRefused(log, cmd, instance(req), we)
			return errorsv1.Fail[Res](we), nil
		}
		return errorsv1.Ok(res), nil
	}
}

// logRefused records a command the agent turned away because of the request
// itself or the caller, the only trace on this side of a refusal.
func logRefused(log *slog.Logger, cmd, instance string, e *errorsv1.Error) {
	switch e.Code {
	case errorsv1.CodeInvalidArgument, errorsv1.CodeUnauthenticated, errorsv1.CodePermissionDenied:
		log.Warn("command refused", "command", cmd, "instance", instance, "code", string(e.Code), "reason", errorsv1.Reason(e), "message", e.Message)
	}
}

// toWireError sends the agent's own errors as they are and hides everything
// else: an internal failure's detail stays in the logs (G-35).
func toWireError(err error, log *slog.Logger) *errorsv1.Error {
	var e *errorsv1.Error
	if errors.As(err, &e) {
		return e
	}
	log.Error("command failed", "err", err)
	return errorsv1.New(errorsv1.CodeInternal, "internal error")
}

// publisher is the part of the NATS connection the tick loop needs.
type publisher interface {
	Publish(ctx context.Context, subject string, payload any) error
}

// tickLoop runs the agent's supervision pass every d and publishes the
// heartbeat it returns. A pass that fails publishes nothing: a stale
// heartbeat is the signal creator's placement already understands.
func tickLoop(ctx context.Context, ag *agent.Agent, pub publisher, d time.Duration, log *slog.Logger) {
	var rl errRateLimit
	loop(ctx, d, func(ctx context.Context) {
		hb, err := ag.Tick(ctx)
		if err != nil {
			if ctx.Err() == nil && rl.allow(err.Error(), time.Now()) {
				log.Error("tick", "err", err)
			}
			return
		}
		if err := pub.Publish(ctx, agentv1.SubjHeartbeat, hb); err != nil {
			if ctx.Err() == nil && rl.allow("publish: "+err.Error(), time.Now()) {
				log.Error("heartbeat not published", "err", err)
			}
			return
		}
		rl.reset()
	})
}

// errRateLimit lets a repeated identical error through once a minute.
type errRateLimit struct {
	mu   sync.Mutex
	last string
	at   time.Time
}

func (r *errRateLimit) allow(msg string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg == r.last && now.Sub(r.at) < time.Minute {
		return false
	}
	r.last, r.at = msg, now
	return true
}

func (r *errRateLimit) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = ""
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
