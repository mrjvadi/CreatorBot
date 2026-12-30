// Package fake is an in-memory runtime.Runtime for tests.
//
// It keeps just enough of an engine's behaviour to make the agent's decisions
// observable: unique names, a created → running → exited life, labels, and an
// ordered record of every call. The knobs (Exit, SetUnavailable, BeforeCreate)
// let a test produce the situations that are rare on a real engine and fatal
// when mishandled: a 409 race, a crash, an engine that is down.
package fake

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// ErrCrash is what a crashed fake engine reports. It is always joined with
// runtime.ErrUnavailable, so code that treats "engine down" as "stop, change
// nothing, retry later" treats a simulated crash of the agent the same way
// (see CrashBefore and CrashAfter).
var ErrCrash = errors.New("fake: simulated crash")

// Runtime is safe for concurrent use.
type Runtime struct {
	mu          sync.Mutex
	byID        map[string]*runtime.State
	images      []runtime.Image
	specs       []runtime.Spec
	calls       []string
	next        int
	unavailable bool
	clock       func() time.Time

	// Fault injection. ops counts the mutating calls (create, start, stop,
	// remove, rename) that reached the engine since the last Revive.
	ops         int
	crashBefore int // the Nth mutating call fails without effect; 0 = off
	crashAfter  int // the Nth takes effect and reports ErrCrash; 0 = off
	dead        bool

	// BeforeCreate runs inside Create before the name is checked and without
	// the fake's lock held, so a test can slip a competing container in
	// (AddContainer) and make this Create lose the race.
	BeforeCreate func(runtime.Spec)

	// BeforeStop and BeforeRemove run before the call takes effect, without
	// the lock held; a test uses them to assert what must already be true.
	BeforeStop   func(name string)
	BeforeRemove func(name string)

	// BeforeStart runs before a Start takes effect, without the lock held.
	BeforeStart func(name string)

	// AfterOp runs after every mutating call that took effect, with the
	// call as Calls records it, without the lock held. A test uses it to
	// assert an invariant at every step (never two running, ...).
	AfterOp func(call string)

	// StopErr and RemoveErr, when set, make that call fail once per value.
	StopErr   error
	RemoveErr error
	// CreateErr makes the next Create fail with it, once.
	CreateErr error
	// StartErr and RenameErr make the next Start or Rename fail, once.
	StartErr  error
	RenameErr error

	// KillCode is the exit code a Stop gives a running container (0, a clean
	// exit, unless a test sets 137 to look like a kill).
	KillCode int
}

// New returns an empty engine.
func New() *Runtime {
	return &Runtime{byID: map[string]*runtime.State{}, clock: time.Now}
}

// SetClock sets the time used for StartedAt and FinishedAt.
func (r *Runtime) SetClock(f func() time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock = f
}

// SetUnavailable makes every call fail with runtime.ErrUnavailable.
func (r *Runtime) SetUnavailable(v bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unavailable = v
}

// CrashBefore arms a crash at the nth mutating call from now: that call fails
// without any effect, and so does every call after it, until Revive. It is
// the agent process dying just before the engine call.
func (r *Runtime) CrashBefore(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ops, r.crashBefore, r.crashAfter, r.dead = 0, n, 0, false
}

// CrashAfter arms a crash at the nth mutating call from now: that call takes
// effect but reports ErrCrash, and every call after it fails, until Revive.
// It is the agent dying after the engine acted and before it wrote down that
// it had.
func (r *Runtime) CrashAfter(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ops, r.crashBefore, r.crashAfter, r.dead = 0, 0, n, false
}

// Crashed reports whether an armed crash has happened.
func (r *Runtime) Crashed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dead
}

// Revive ends a crash and disarms the injection: the engine is reachable
// again, as when a new agent process starts.
func (r *Runtime) Revive() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ops, r.crashBefore, r.crashAfter, r.dead = 0, 0, 0, false
}

// Ops returns how many mutating calls reached the engine since the last
// CrashBefore, CrashAfter or Revive.
func (r *Runtime) Ops() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ops
}

// ResetCalls forgets the recorded calls (not the containers or specs).
func (r *Runtime) ResetCalls() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = nil
}

// Containers returns every container, ordered by name.
func (r *Runtime) Containers() []runtime.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]runtime.State, 0, len(r.byID))
	for _, c := range r.byID {
		out = append(out, copyState(*c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// mutating is called under the lock at the top of every mutating call. It
// reports a crash before the effect, or tells the caller (after=true) to
// crash once the effect is done.
func (r *Runtime) mutating() (after bool, err error) {
	if r.dead {
		return false, errors.Join(runtime.ErrUnavailable, ErrCrash)
	}
	r.ops++
	if r.crashBefore != 0 && r.ops == r.crashBefore {
		r.dead = true
		return false, errors.Join(runtime.ErrUnavailable, ErrCrash)
	}
	if r.crashAfter != 0 && r.ops == r.crashAfter {
		r.dead = true
		return true, nil
	}
	return false, nil
}

func crashed(after bool) error {
	if after {
		return errors.Join(runtime.ErrUnavailable, ErrCrash)
	}
	return nil
}

// AddImage puts an image on the machine.
func (r *Runtime) AddImage(img runtime.Image) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.images = append(r.images, img)
}

// RemoveImage takes an image off the machine.
func (r *Runtime) RemoveImage(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.images[:0]
	for _, img := range r.images {
		if img.ID != id {
			out = append(out, img)
		}
	}
	r.images = out
}

// AddContainer inserts a container as it is, with a fresh id if State.ID is
// empty. It is how a test creates an unmanaged container, or one that was
// there before the agent started.
func (r *Runtime) AddContainer(st runtime.State) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st.ID == "" {
		r.next++
		st.ID = fmt.Sprintf("c%04d", r.next)
	}
	if st.Status == "" {
		st.Status = "created"
	}
	cp := st
	cp.Labels = cloneLabels(st.Labels)
	r.byID[st.ID] = &cp
	return st.ID
}

// Mutate changes a container in place, found by name.
func (r *Runtime) Mutate(name string, f func(*runtime.State)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.byName(name)
	if c == nil {
		return false
	}
	f(c)
	return true
}

// Exit makes a container exit with code, as a crash would.
func (r *Runtime) Exit(name string, code int) bool {
	return r.Mutate(name, func(c *runtime.State) {
		c.Status = "exited"
		c.ExitCode = code
		c.FinishedAt = r.clock()
	})
}

// Container returns one container by name.
func (r *Runtime) Container(name string) (runtime.State, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.byName(name); c != nil {
		return copyState(*c), true
	}
	return runtime.State{}, false
}

// Specs returns every spec Create accepted, in order.
func (r *Runtime) Specs() []runtime.Spec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.Spec(nil), r.specs...)
}

// Calls returns the mutating calls in order, e.g. "create inst-a",
// "start inst-a", "stop inst-a", "remove inst-a".
func (r *Runtime) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// Count returns how many recorded calls equal call.
func (r *Runtime) Count(call string) int {
	n := 0
	for _, c := range r.Calls() {
		if c == call {
			n++
		}
	}
	return n
}

func (r *Runtime) byName(name string) *runtime.State {
	for _, c := range r.byID {
		if c.Name == name || c.ID == name {
			return c
		}
	}
	return nil
}

func (r *Runtime) down() error {
	if r.unavailable || r.dead {
		return runtime.ErrUnavailable
	}
	return nil
}

// Create implements runtime.Runtime.
func (r *Runtime) Create(ctx context.Context, spec runtime.Spec) (string, error) {
	if hook := r.BeforeCreate; hook != nil {
		hook(spec)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	r.mu.Lock()
	if err := r.down(); err != nil {
		r.mu.Unlock()
		return "", err
	}
	if err := r.CreateErr; err != nil {
		r.CreateErr = nil
		r.mu.Unlock()
		return "", err
	}
	after, err := r.mutating()
	if err != nil {
		r.mu.Unlock()
		return "", err
	}
	if r.byName(spec.Name) != nil {
		r.mu.Unlock()
		return "", runtime.ErrConflict
	}
	r.next++
	id := fmt.Sprintf("c%04d", r.next)
	r.byID[id] = &runtime.State{
		ID: id, Name: spec.Name, Image: spec.Image, Labels: cloneLabels(spec.Labels),
		Env: append([]string(nil), spec.Env...), Status: "created", MemoryBytes: spec.MemoryBytes,
	}
	r.specs = append(r.specs, spec)
	call := "create " + spec.Name
	r.calls = append(r.calls, call)
	hook := r.AfterOp
	r.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	return id, crashed(after)
}

// Start implements runtime.Runtime.
func (r *Runtime) Start(ctx context.Context, id string) error {
	r.mu.Lock()
	name := ""
	if c := r.byName(id); c != nil {
		name = c.Name
	}
	hook := r.BeforeStart
	r.mu.Unlock()
	if hook != nil {
		hook(name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	r.mu.Lock()
	if err := r.down(); err != nil {
		r.mu.Unlock()
		return err
	}
	if err := r.StartErr; err != nil {
		r.StartErr = nil
		r.mu.Unlock()
		return err
	}
	after, err := r.mutating()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	c := r.byName(id)
	if c == nil {
		r.mu.Unlock()
		return runtime.ErrNotFound
	}
	call := "start " + c.Name
	r.calls = append(r.calls, call)
	c.Status = "running"
	c.StartedAt = r.clock()
	after2 := r.AfterOp
	r.mu.Unlock()
	if after2 != nil {
		after2(call)
	}
	return crashed(after)
}

// Stop implements runtime.Runtime.
func (r *Runtime) Stop(ctx context.Context, id string, _ time.Duration) error {
	r.mu.Lock()
	name := ""
	if c := r.byName(id); c != nil {
		name = c.Name
	}
	hook := r.BeforeStop
	r.mu.Unlock()
	if hook != nil {
		hook(name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	r.mu.Lock()
	if err := r.down(); err != nil {
		r.mu.Unlock()
		return err
	}
	if err := r.StopErr; err != nil {
		r.StopErr = nil
		r.mu.Unlock()
		return err
	}
	after, err := r.mutating()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	c := r.byName(id)
	if c == nil {
		r.mu.Unlock()
		return runtime.ErrNotFound
	}
	call := "stop " + c.Name
	r.calls = append(r.calls, call)
	if c.Status == "running" {
		c.Status = "exited"
		c.ExitCode = r.KillCode
		c.FinishedAt = r.clock()
	}
	post := r.AfterOp
	r.mu.Unlock()
	if post != nil {
		post(call)
	}
	return crashed(after)
}

// Rename implements runtime.Runtime.
func (r *Runtime) Rename(ctx context.Context, id, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if err := r.down(); err != nil {
		r.mu.Unlock()
		return err
	}
	if err := r.RenameErr; err != nil {
		r.RenameErr = nil
		r.mu.Unlock()
		return err
	}
	after, err := r.mutating()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	c := r.byName(id)
	if c == nil {
		r.mu.Unlock()
		return runtime.ErrNotFound
	}
	if c.Name != name {
		if other := r.byName(name); other != nil && other != c {
			r.mu.Unlock()
			return runtime.ErrConflict
		}
	}
	call := "rename " + c.Name + " " + name
	r.calls = append(r.calls, call)
	c.Name = name
	hook := r.AfterOp
	r.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	return crashed(after)
}

// Remove implements runtime.Runtime.
func (r *Runtime) Remove(ctx context.Context, id string) error {
	r.mu.Lock()
	name := ""
	if c := r.byName(id); c != nil {
		name = c.Name
	}
	hook := r.BeforeRemove
	r.mu.Unlock()
	if hook != nil {
		hook(name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	r.mu.Lock()
	if err := r.down(); err != nil {
		r.mu.Unlock()
		return err
	}
	if err := r.RemoveErr; err != nil {
		r.RemoveErr = nil
		r.mu.Unlock()
		return err
	}
	after, err := r.mutating()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	c := r.byName(id)
	if c == nil {
		r.mu.Unlock()
		return runtime.ErrNotFound
	}
	call := "remove " + c.Name
	r.calls = append(r.calls, call)
	delete(r.byID, c.ID)
	post := r.AfterOp
	r.mu.Unlock()
	if post != nil {
		post(call)
	}
	return crashed(after)
}

// Inspect implements runtime.Runtime.
func (r *Runtime) Inspect(_ context.Context, nameOrID string) (runtime.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.down(); err != nil {
		return runtime.State{}, err
	}
	c := r.byName(nameOrID)
	if c == nil {
		return runtime.State{}, runtime.ErrNotFound
	}
	return copyState(*c), nil
}

// List implements runtime.Runtime. Results are ordered by name.
func (r *Runtime) List(_ context.Context, label, value string) ([]runtime.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.down(); err != nil {
		return nil, err
	}
	var out []runtime.State
	for _, c := range r.byID {
		if v, ok := c.Labels[label]; ok && v == value {
			out = append(out, copyState(*c))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Images implements runtime.Runtime.
func (r *Runtime) Images(_ context.Context) ([]runtime.Image, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.down(); err != nil {
		return nil, err
	}
	return append([]runtime.Image(nil), r.images...), nil
}

func cloneLabels(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyState(s runtime.State) runtime.State {
	s.Labels = cloneLabels(s.Labels)
	s.Env = append([]string(nil), s.Env...)
	return s
}

var _ runtime.Runtime = (*Runtime)(nil)
