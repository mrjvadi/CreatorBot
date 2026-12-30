package forcejoin

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/membership"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/runreport"
)

const subjectPrefix = "lock:"

// Subject names a lock's runs in kit/runreport.
func Subject(id int64) string { return subjectPrefix + strconv.FormatInt(id, 10) }

// Reports keeps the runs of the locks (kit/runreport): one run for each time a
// lock is on, what people did with it, and the outages of its chat.
type Reports struct {
	Runs     *runreport.Store
	Recorder *runreport.Recorder
	// Repo is the lock storage itself, not the one Track returns.
	Repo     Repo
	Verifier Verifier
	Members  Members
	// Notify sends one message to the admins who manage locks.
	Notify func(ctx context.Context, say Notice)
	Log    *slog.Logger
}

// NewReports wires Reports over a tenant's pool: the report tables (see
// runreport.Schema) and the product's lock storage. Set Notify after.
func NewReports(pool *pgxpool.Pool, repo Repo, v Verifier, m Members, log *slog.Logger) *Reports {
	runs := runreport.NewStore(pool, nil)
	x := &Reports{Runs: runs, Recorder: runreport.NewRecorder(runs, log), Repo: repo, Verifier: v, Members: m, Log: log}
	runs.Ended = x.Ended
	return x
}

func (x *Reports) warn(what string, err error) {
	if err != nil && x.Log != nil {
		x.Log.Warn("forcejoin: "+what, "err", err)
	}
}

// Observe is Config.Observe.
func (x *Reports) Observe(_ context.Context, user int64, it Item, in bool) {
	if in {
		x.Recorder.Join(Subject(it.LockID), user, runreport.SourceCheck)
		return
	}
	x.Recorder.View(Subject(it.LockID), user, true)
}

// OnMember records a chat_member update of a locked chat: was and is say
// whether the user was and is inside, byLink that an invite link was used.
func (x *Reports) OnMember(ctx context.Context, chat, user int64, was, is, byLink bool) {
	if was == is {
		return
	}
	locks, err := x.Repo.Locks(ctx)
	if err != nil {
		x.warn("read locks", err)
		return
	}
	for _, l := range locks {
		switch {
		case l.ChatID != chat || chat == 0:
		case is && byLink:
			x.Recorder.Join(Subject(l.ID), user, runreport.SourceLink)
		case is:
			x.Recorder.Join(Subject(l.ID), user, runreport.SourceUpdate)
		default:
			x.Recorder.Leave(Subject(l.ID), user, false)
		}
	}
}

// Waiting removes the items whose run has not started. When that cannot be
// read, everything is kept: a failure never drops a lock.
func (x *Reports) Waiting(ctx context.Context, items []Item) []Item {
	waiting, err := x.Runs.Waiting(ctx)
	if err != nil {
		x.warn("read start times", err)
		return items
	}
	return slices.DeleteFunc(items, func(it Item) bool { return it.LockID != 0 && waiting[Subject(it.LockID)] })
}

func label(l Lock) string {
	if l.Title != "" {
		return l.Title
	}
	if l.ChatID != 0 {
		return strconv.FormatInt(l.ChatID, 10)
	}
	return l.URL
}

func detail(l Lock) string { return strings.TrimSpace(strconv.FormatInt(l.ChatID, 10) + " " + l.URL) }

// Sync makes the runs match the locks; call it at start. A lock from before
// reports gets a run that says when it began; one whose run a limit closed,
// but which is still on, is switched off.
func (x *Reports) Sync(ctx context.Context) error {
	locks, err := x.Repo.Locks(ctx)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, l := range locks {
		live[Subject(l.ID)] = true
		if err := x.match(ctx, l); err != nil {
			return err
		}
	}
	runs, err := x.Runs.LiveRuns(ctx)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if strings.HasPrefix(r.Subject, subjectPrefix) && !live[r.Subject] {
			if err := x.Runs.End(ctx, r.Subject, runreport.EndRemoved); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *Reports) match(ctx context.Context, l Lock) error {
	subject := Subject(l.ID)
	if !l.Active {
		return x.Runs.End(ctx, subject, runreport.EndManual)
	}
	last, _, err := x.Runs.List(ctx, subject, 1, 0)
	if err != nil {
		return err
	}
	if len(last) > 0 && last[0].EndedAt != nil && byLimit(last[0].EndReason) {
		return x.switchOff(ctx, l.ID)
	}
	return x.ensure(ctx, l)
}

func byLimit(reason string) bool {
	return reason == runreport.EndMembers || reason == runreport.EndViewers || reason == runreport.EndTime
}

func (x *Reports) ensure(ctx context.Context, l Lock) error {
	// Only the first run of a lock began when the lock did; a later one, after
	// it was switched off, begins now.
	_, earlier, err := x.Runs.List(ctx, Subject(l.ID), 1, 0)
	if err != nil {
		return err
	}
	since := l.CreatedAt
	if earlier > 0 {
		since = time.Time{}
	}
	if _, err := x.Runs.Ensure(ctx, Subject(l.ID), label(l), detail(l), since); err != nil {
		return err
	}
	return x.Runs.Describe(ctx, Subject(l.ID), label(l), detail(l))
}

func (x *Reports) switchOff(ctx context.Context, id int64) error {
	off := false
	_, err := x.Repo.Patch(ctx, id, Patch{Active: &off})
	if errors.Is(err, pgstore.ErrNotFound) {
		return nil
	}
	return err
}

// Ended is runreport.Store.Ended: a limit closes the lock, once, and the
// admins are told.
func (x *Reports) Ended(ctx context.Context, r runreport.Run) {
	raw, ok := strings.CutPrefix(r.Subject, subjectPrefix)
	id, err := strconv.ParseInt(raw, 10, 64)
	if !ok || err != nil {
		return
	}
	x.warn("switch off a full lock", x.switchOff(ctx, id))
	x.notify(ctx, endedText(r))
}

func (x *Reports) notify(ctx context.Context, say Notice) {
	if x.Notify != nil {
		x.Notify(ctx, say)
	}
}

// Keep matches the run of l to it: a product whose changes to a lock do not go
// through Track calls it after one.
func (x *Reports) Keep(ctx context.Context, l Lock) {
	if !l.Active {
		x.warn("end a run", x.Runs.End(ctx, Subject(l.ID), runreport.EndManual))
		return
	}
	x.warn("keep a run", x.ensure(ctx, l))
}

// Drop ends the run of a lock that was removed; the report stays.
func (x *Reports) Drop(ctx context.Context, id int64) {
	x.warn("end a run", x.Runs.End(ctx, Subject(id), runreport.EndRemoved))
}

// Full ends the run of a lock its own member cap has closed.
func (x *Reports) Full(ctx context.Context, id int64) {
	x.warn("end a run", x.Runs.End(ctx, Subject(id), runreport.EndMembers))
}

// Track is repo with the runs kept up to date on every change the owner makes.
// A report failure is logged and never fails the change.
func (x *Reports) Track(repo Repo) Repo { return tracked{repo, x} }

type tracked struct {
	Repo
	x *Reports
}

func (t tracked) Add(ctx context.Context, l Lock) (Lock, error) {
	out, err := t.Repo.Add(ctx, l)
	if err == nil && out.Active {
		t.x.Keep(ctx, out)
	}
	return out, err
}

func (t tracked) Patch(ctx context.Context, id int64, p Patch) (Lock, error) {
	out, err := t.Repo.Patch(ctx, id, p)
	if err == nil {
		t.x.Keep(ctx, out)
	}
	return out, err
}

func (t tracked) Delete(ctx context.Context, id int64) error {
	err := t.Repo.Delete(ctx, id)
	if err == nil {
		t.x.Drop(ctx, id)
	}
	return err
}

// check is runreport.Checker over the locks' chats.
func (x *Reports) check(ctx context.Context, subject string, user int64) (in, known bool) {
	run, err := x.Runs.Live(ctx, subject)
	chat := int64(0)
	switch {
	case err == nil:
		first, _, _ := strings.Cut(run.Detail, " ")
		chat, _ = strconv.ParseInt(first, 10, 64)
	case errors.Is(err, pgstore.ErrNotFound): // the run ended during the outage
		if chat, err = x.chatOf(ctx, subject); err != nil {
			return false, false
		}
	default:
		return false, false
	}
	switch x.Members.Check(ctx, chat, user).Verdict {
	case membership.In:
		return true, true
	case membership.Out:
		return false, true
	}
	return false, false
}

func (x *Reports) chatOf(ctx context.Context, subject string) (int64, error) {
	last, _, err := x.Runs.List(ctx, subject, 1, 0)
	if err != nil || len(last) == 0 {
		return 0, errors.Join(err, pgstore.ErrNotFound)
	}
	first, _, _ := strings.Cut(last[0].Detail, " ")
	return strconv.ParseInt(first, 10, 64)
}
