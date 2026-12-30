// Package broker is nilopsd's judgement: who may ask, what the catalogue
// allows, and what is changed only after its own confirmation (SPEC-4).
package broker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/ops/catalog"
	"github.com/mrjvadi/nilagent/internal/ops/store"
)

const (
	// confirmFor is how long a confirmation may be pressed.
	confirmFor = 2 * time.Minute
	// The limits also bound what a taken-over agent can do with an owner's id.
	asksPerMinute   = 20
	restartsPerHour = 6

	restartAudit = "nil.bot.restart"
	kindAsk      = "ask"
	kindChange   = "change"
)

// Platform is what the broker asks the other services.
type Platform interface {
	Report(ctx context.Context) (creatorv1.Reports, error)
	Stats(ctx context.Context) (creatorv1.Stats, error)
	User(ctx context.Context, id int64) (creatorv1.AdminUserDetail, error)
	Newest(ctx context.Context, limit, offset int) (creatorv1.InstanceList, error)
	Find(ctx context.Context, username string) (creatorv1.Instance, error)
	Restart(ctx context.Context, instance string, owner int64) error
	Audit(ctx context.Context, action, target string, owner int64, done bool) error
	Overview(ctx context.Context) (monitorv1.Overview, error)
	Errors(ctx context.Context, limit int) (monitorv1.ErrorList, error)
}

// Store keeps the confirmations and the log.
type Store interface {
	Put(ctx context.Context, c store.Confirmation, now time.Time) error
	Take(ctx context.Context, c store.Confirmation, now time.Time) (string, error)
	Add(ctx context.Context, e store.Entry, now time.Time) error
	AddWithin(ctx context.Context, e store.Entry, most int, window time.Duration, now time.Time) (bool, error)
}

// Broker answers the two operations.
type Broker struct {
	// Owners are the only Telegram ids served. None: everything is refused. It
	// comes from the environment and nothing changes it at run time.
	Owners   []int64
	Store    Store
	Platform Platform
	Words    *lang.Bundle
	Now      func() time.Time
	Zone     *time.Location
	Log      *slog.Logger
}

func refuse(code errorsv1.Code, message string) error { return errorsv1.New(code, message) }

// admit is the check both operations start with.
func (b *Broker) admit(owner int64, action string, args map[string]string) (catalog.Action, error) {
	if !slices.Contains(b.Owners, owner) {
		b.Log.Warn("refused: not an owner", "owner", owner)
		return catalog.Action{}, refuse(errorsv1.CodePermissionDenied, "not an owner")
	}
	a, err := catalog.Check(action, args)
	if err != nil {
		b.Log.Warn("refused: not in the catalogue", "owner", owner)
		return a, refuse(errorsv1.CodeInvalidArgument, "not an action of the catalogue")
	}
	return a, nil
}

func (b *Broker) printer(code string) lang.Printer {
	if code != "en" {
		code = "fa"
	}
	return b.Words.Printer(code)
}

func entry(owner int64, kind string, a catalog.Action, outcome string) store.Entry {
	return store.Entry{Owner: owner, Kind: kind, Action: a.Name, Args: a.Canonical(), Outcome: outcome}
}

// Run does a read, or makes the confirmation of a change.
func (b *Broker) Run(ctx context.Context, r nilopsv1.RunRequest) (nilopsv1.Reply, error) {
	a, err := b.admit(r.Owner, r.Action, r.Args)
	if err != nil {
		return nilopsv1.Reply{}, err
	}
	p := b.printer(r.Lang)
	ok, err := b.Store.AddWithin(ctx, entry(r.Owner, kindAsk, a, ""), asksPerMinute, time.Minute, b.Now())
	switch {
	case err != nil:
		return nilopsv1.Reply{}, err
	case !ok:
		return nilopsv1.Reply{Text: p.T("ops.limit")}, nil
	case a.Risk == catalog.Change:
		return b.propose(ctx, p, r.Owner, a)
	}
	text, err := b.read(ctx, p, r.Owner, a)
	if err != nil {
		return b.said(p, a, err), nil
	}
	return nilopsv1.Reply{Text: text}, nil
}

// said is what the owner is told when a service would not answer.
func (b *Broker) said(p lang.Printer, a catalog.Action, err error) nilopsv1.Reply {
	key := "ops.unavailable"
	switch {
	case errorsv1.CodeOf(err) == errorsv1.CodeNotFound:
		key = "ops.notfound"
	case errorsv1.Reason(err) == creatorv1.ReasonTooSoon:
		key = "ops.restart.too_soon"
	case a.Risk == catalog.Change && errorsv1.CodeOf(err) == errorsv1.CodeFailedPrecondition:
		key = "ops.restart.not_running"
	case a.Risk == catalog.Change:
		key = "ops.restart.failed"
	}
	b.Log.Info("service did not do it", "action", a.Name, "err", err)
	return nilopsv1.Reply{Text: p.T(key)}
}

// propose looks the bot up and keeps the change until the button.
func (b *Broker) propose(ctx context.Context, p lang.Printer, owner int64, a catalog.Action) (nilopsv1.Reply, error) {
	bot, err := b.Platform.Find(ctx, a.Args[nilopsv1.ArgBot])
	if err != nil {
		return b.said(p, catalog.Action{Name: a.Name, Risk: catalog.Read}, err), nil
	}
	n := make([]byte, 16)
	_, _ = rand.Read(n) // never fails
	c := store.Confirmation{Token: hex.EncodeToString(n), Owner: owner, Action: a.Name, Args: a.Canonical(),
		Target: bot.ID, Expires: b.Now().Add(confirmFor)}
	if err := b.Store.Put(ctx, c, b.Now()); err != nil {
		return nilopsv1.Reply{}, err
	}
	return nilopsv1.Reply{Text: restartQuestion(p, a, bot),
		Confirm: &nilopsv1.Confirm{Token: c.Token, Action: a.Name, Args: a.Args, Expires: c.Expires}}, nil
}

// Confirm uses a confirmation once: it does the change, or drops it.
func (b *Broker) Confirm(ctx context.Context, r nilopsv1.ConfirmRequest) (nilopsv1.Reply, error) {
	a, err := b.admit(r.Owner, r.Action, r.Args)
	if err != nil {
		return nilopsv1.Reply{}, err
	}
	if a.Risk != catalog.Change {
		return nilopsv1.Reply{}, refuse(errorsv1.CodeInvalidArgument, "that action needs no confirmation")
	}
	target, err := b.Store.Take(ctx, store.Confirmation{Token: r.Token, Owner: r.Owner, Action: a.Name, Args: a.Canonical()}, b.Now())
	if errors.Is(err, store.ErrRefused) {
		b.Log.Warn("refused: confirmation", "owner", r.Owner, "action", a.Name)
		return nilopsv1.Reply{}, refuse(errorsv1.CodeFailedPrecondition, "the confirmation is not valid any more")
	}
	if err != nil {
		return nilopsv1.Reply{}, err
	}
	p := b.printer(r.Lang)
	if !r.Yes {
		return nilopsv1.Reply{Text: p.T("ops.restart.dropped")}, b.Store.Add(ctx, entry(r.Owner, kindChange+".dropped", a, ""), b.Now())
	}
	return b.restart(ctx, p, r.Owner, a, target)
}

// restart is written to the log before it is done: what cannot be recorded is
// not done.
func (b *Broker) restart(ctx context.Context, p lang.Printer, owner int64, a catalog.Action, target string) (nilopsv1.Reply, error) {
	ok, err := b.Store.AddWithin(ctx, entry(owner, kindChange, a, "doing"), restartsPerHour, time.Hour, b.Now())
	if err != nil {
		return nilopsv1.Reply{}, err
	}
	if !ok {
		return nilopsv1.Reply{Text: p.T("ops.restart.limit")}, nil
	}
	failed := b.Platform.Restart(ctx, target, owner)
	outcome := "done"
	if failed != nil {
		outcome = string(errorsv1.CodeOf(failed))
	}
	// Recorded even when the agent has stopped waiting.
	keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := b.Store.Add(keep, entry(owner, kindChange+".result", a, outcome), b.Now()); err != nil {
		b.Log.Error("restart result not logged", "err", err)
	}
	if err := b.Platform.Audit(keep, restartAudit, target, owner, failed == nil); err != nil {
		b.Log.Error("restart not in the panel's audit", "err", err)
	}
	if failed != nil {
		return b.said(p, a, failed), nil
	}
	return nilopsv1.Reply{Text: p.T("ops.restart.done", lang.V{"bot": a.Args[nilopsv1.ArgBot]})}, nil
}
