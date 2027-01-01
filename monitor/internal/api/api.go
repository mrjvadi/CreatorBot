// Package api answers the operator panel on svc.v1.monitor.*.
package api

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/monitor/internal/alert"
	"github.com/mrjvadi/monitor/internal/store"
)

const defaultPage = 50

// nilopsService is the broker of the agent's management. It reads the live
// state and the errors; every other operation is closed to it.
const nilopsService = "nilops"

// API holds what the operations need.
type API struct {
	Store   *store.Store
	Callers []string
	Now     func() time.Time
	Log     *slog.Logger
}

// Serve registers every operation.
func (a *API) Serve(conn *natsx.Conn) error {
	handlers := map[string]natsx.Handler{
		monitorv1.SubjOverview:      handle(a, a.overview, func(r monitorv1.Request) agentv1.Caller { return r.Caller }, nilopsService),
		monitorv1.SubjErrors:        handle(a, a.errors, func(r monitorv1.ListErrors) agentv1.Caller { return r.Caller }, nilopsService),
		monitorv1.SubjError:         handle(a, a.error, errorCaller),
		monitorv1.SubjErrorResolve:  handle(a, a.resolve, errorCaller),
		monitorv1.SubjBot:           handle(a, a.bot, func(r monitorv1.BotRef) agentv1.Caller { return r.Caller }),
		monitorv1.SubjAlerts:        handle(a, a.alerts, func(r monitorv1.ListAlerts) agentv1.Caller { return r.Caller }),
		monitorv1.SubjAlertAck:      handle(a, a.ack, func(r monitorv1.AlertRef) agentv1.Caller { return r.Caller }),
		monitorv1.SubjAlertMute:     handle(a, a.mute, func(r monitorv1.MuteAlert) agentv1.Caller { return r.Caller }),
		monitorv1.SubjRecipients:    handle(a, a.recipients, func(r monitorv1.Request) agentv1.Caller { return r.Caller }),
		monitorv1.SubjRecipientsSet: handle(a, a.setRecipients, func(r monitorv1.SetRecipients) agentv1.Caller { return r.Caller }),
		monitorv1.SubjSettings:      handle(a, a.settings, func(r monitorv1.Request) agentv1.Caller { return r.Caller }),
		monitorv1.SubjSettingsSet:   handle(a, a.setSetting, func(r monitorv1.SetSetting) agentv1.Caller { return r.Caller }),
		monitorv1.SubjForget:        handle(a, a.forget, func(r monitorv1.Forget) agentv1.Caller { return r.Caller }),
		monitorv1.SubjLogin:         handle(a, a.login, func(r monitorv1.LoginEvent) agentv1.Caller { return r.Caller }),
		monitorv1.SubjActions:       handle(a, a.actions, func(r monitorv1.ListActions) agentv1.Caller { return r.Caller }),
	}
	for _, subject := range monitorv1.AllSubjects() {
		if err := conn.QueueRespond(subject, monitorv1.Queue, handlers[subject]); err != nil {
			return err
		}
	}
	return nil
}

func errorCaller(r monitorv1.ErrorRef) agentv1.Caller { return r.Caller }

// allowed reports a verified caller of every operation, or one of also.
// Authentication is the signed transport identity; this is the caller list.
func (a *API) allowed(ctx context.Context, c agentv1.Caller, also ...string) bool {
	if !identity.Matches(ctx, c.ServiceID) {
		return false
	}
	return slices.Contains(a.Callers, c.ServiceID) || slices.Contains(also, c.ServiceID)
}

// handle turns a typed operation into a transport handler. The caller is
// checked before the request is looked at (also are callers of this operation
// alone), and an internal failure's detail
// stays in the log.
func handle[Req, Res any](a *API, fn func(context.Context, Req) (Res, error), caller func(Req) agentv1.Caller, also ...string) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil //nolint:nilerr // the refusal is the reply
		}
		if !a.allowed(ctx, caller(req), also...) {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodePermissionDenied, "not allowed")), nil
		}
		res, err := fn(ctx, req)
		if err == nil {
			return errorsv1.Ok(res), nil
		}
		var wire *errorsv1.Error
		switch {
		case errors.As(err, &wire):
		case errors.Is(err, store.ErrNotFound):
			wire = errorsv1.New(errorsv1.CodeNotFound, "no such record")
		default:
			a.Log.Error("monitor operation", "err", err)
			wire = errorsv1.New(errorsv1.CodeInternal, "internal error")
		}
		return errorsv1.Fail[Res](wire), nil
	}
}

func invalid(msg string) error { return errorsv1.New(errorsv1.CodeInvalidArgument, msg) }

func page(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultPage
	}
	return min(limit, monitorv1.MaxPage), max(offset, 0)
}

func (a *API) overview(ctx context.Context, _ monitorv1.Request) (monitorv1.Overview, error) {
	now := a.Now()
	out := monitorv1.Overview{At: now}
	var err error
	if out.Servers, err = a.Store.Servers(ctx); err != nil {
		return out, err
	}
	for i := range out.Servers {
		out.Servers[i].Silent = now.Sub(out.Servers[i].LastHeartbeat) > alert.SilentAfter
	}
	if out.Components, err = a.Store.Components(ctx); err != nil {
		return out, err
	}
	open, err := a.Store.OpenAlerts(ctx)
	if err != nil {
		return out, err
	}
	out.OpenAlerts = len(open)
	out.OpenErrors, _, err = a.Store.Counts(ctx, now)
	return out, err
}

func (a *API) errors(ctx context.Context, r monitorv1.ListErrors) (monitorv1.ErrorList, error) {
	switch r.Status {
	case "", monitorv1.ErrorsOpen, monitorv1.ErrorsResolved, monitorv1.ErrorsAll:
	default:
		return monitorv1.ErrorList{}, invalid("unknown status")
	}
	limit, offset := page(r.Limit, r.Offset)
	return a.Store.Errors(ctx, r.Status, r.Source, limit, offset)
}

func (a *API) error(ctx context.Context, r monitorv1.ErrorRef) (monitorv1.ErrorDetail, error) {
	return a.Store.Error(ctx, r.ID)
}

func (a *API) resolve(ctx context.Context, r monitorv1.ErrorRef) (monitorv1.ErrorGroup, error) {
	if r.Operator == "" {
		return monitorv1.ErrorGroup{}, invalid("operator is required")
	}
	if err := a.Store.Resolve(ctx, r.ID, r.Operator, a.Now()); err != nil {
		return monitorv1.ErrorGroup{}, err
	}
	d, err := a.Store.Error(ctx, r.ID)
	return d.ErrorGroup, err
}

func (a *API) bot(ctx context.Context, r monitorv1.BotRef) (monitorv1.Bot, error) {
	id := "bot:" + r.Instance
	c, err := a.Store.Component(ctx, id)
	if err != nil {
		return monitorv1.Bot{}, err
	}
	errs, err := a.Store.ComponentErrors(ctx, id, defaultPage)
	if err != nil {
		return monitorv1.Bot{}, err
	}
	users, err := a.Store.Users(ctx, id)
	return monitorv1.Bot{Component: c, Errors: errs, Users: users}, err
}

func (a *API) alerts(ctx context.Context, r monitorv1.ListAlerts) (monitorv1.AlertList, error) {
	limit, offset := page(r.Limit, r.Offset)
	return a.Store.Alerts(ctx, r.OpenOnly, limit, offset)
}

func (a *API) ack(ctx context.Context, r monitorv1.AlertRef) (monitorv1.Alert, error) {
	if r.Operator == "" {
		return monitorv1.Alert{}, invalid("operator is required")
	}
	out, err := a.Store.Ack(ctx, r.ID, r.Operator, a.Now())
	return out.Alert, err
}

func (a *API) mute(ctx context.Context, r monitorv1.MuteAlert) (monitorv1.Alert, error) {
	if err := r.Validate(); err != nil || r.Operator == "" {
		return monitorv1.Alert{}, invalid("operator and hours of 0, 1, 8 or 24 are required")
	}
	found, err := a.Store.Alert(ctx, r.ID)
	if err != nil {
		return monitorv1.Alert{}, err
	}
	if found.Kind == alert.KindLogin || found.Kind == alert.KindLoginFailed {
		// LAW-MONITOR-02: sign-in reporting has no off switch and no mute.
		return monitorv1.Alert{}, invalid("a sign-in event cannot be muted")
	}
	now := a.Now()
	if err := a.Store.Mute(ctx, found.Key, now.Add(time.Duration(r.Hours)*time.Hour), now); err != nil {
		return monitorv1.Alert{}, err
	}
	found, err = a.Store.Alert(ctx, r.ID)
	return found.Alert, err
}

func (a *API) recipients(ctx context.Context, _ monitorv1.Request) (monitorv1.Recipients, error) {
	return a.Store.People(ctx)
}

func (a *API) setRecipients(ctx context.Context, r monitorv1.SetRecipients) (monitorv1.Recipients, error) {
	if r.Operator == "" {
		return monitorv1.Recipients{}, invalid("an operator is required")
	}
	if err := a.Store.SetPeople(ctx, r.Recipients); errors.Is(err, store.ErrPeople) {
		return monitorv1.Recipients{}, invalid(store.ErrPeople.Error())
	} else if err != nil {
		return monitorv1.Recipients{}, err
	}
	a.Log.Info("recipients changed", "by", r.Operator, "chats", len(r.Chats), "allowed", len(r.Allowed))
	return a.Store.People(ctx)
}

// login records one panel sign-in outcome (LAW-MONITOR-02). The caller list
// is the panel alone, the event shape is validated, and nothing in it is
// free text from the stranger who tried to sign in.
func (a *API) login(ctx context.Context, e monitorv1.LoginEvent) (monitorv1.LoginRecorded, error) {
	if err := e.Validate(); err != nil {
		return monitorv1.LoginRecorded{}, invalid("bad login event")
	}
	if err := a.Store.RecordLogin(ctx, e); err != nil {
		return monitorv1.LoginRecorded{}, err
	}
	return monitorv1.LoginRecorded{Recorded: true}, nil
}
