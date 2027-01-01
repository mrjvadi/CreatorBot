package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/envfile"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// One-shot jobs: today only "migrate", the product image run with the single
// argument "migrate" so a product with a shared database can apply its
// expand-only schema changes before the first instance of a new version runs
// (UPGRADE.md §4).
//
// A job is not an instance. It has no data directory, no instance variables
// and takes no capacity; what it has that an instance must never have is the
// owner credential of the database, read from <product>.migrate.env on this
// server and nowhere else. It leaves no file behind: the container, its
// labels and its exit code are the record, and a restarted agent reads them
// back with List.

const jobPrefix = "job-"

// exitKilled and exitTerminated are what a killed container reports: SIGKILL
// and SIGTERM as 128+n.
const (
	exitKilled     = 137
	exitTerminated = 143
)

func jobName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return jobPrefix + hex.EncodeToString(sum[:])[:24]
}

func isJob(st runtime.State) bool { return st.Labels[LabelJob] != "" }

// Job accepts a one-shot job. The reply says it was recorded; the result is
// Heartbeat.Jobs.
func (a *Agent) Job(ctx context.Context, req agentv1.JobRequest) (agentv1.JobReply, error) {
	var zero agentv1.JobReply
	if err := a.authorize(ctx, req.Caller); err != nil {
		return zero, err
	}
	if err := req.Validate(); err != nil {
		return zero, invalid(err.Error())
	}
	if !productRE.MatchString(req.Product) {
		return zero, invalid("agentv1: product is not a valid id")
	}

	// Admission is one at a time: the "same product and kind in flight" check
	// and the create that follows must not interleave.
	a.jmu.Lock()
	defer a.jmu.Unlock()

	name := jobName(req.Key)
	if st, err := a.d.Runtime.Inspect(ctx, name); err == nil {
		if st.Labels[LabelManaged] == "true" && st.Labels[LabelJobKey] == req.Key {
			return agentv1.JobReply{Key: req.Key, State: a.jobStatusOf(st).State, Duplicate: true}, nil
		}
		return zero, fail(errorsv1.CodeAlreadyExists, ReasonOtherKey, "a container with this name is not this job's")
	} else if !errors.Is(err, runtime.ErrNotFound) {
		return zero, a.engineErr("job", req.Key, err)
	}
	if js, ok := a.jobFail(req.Key); ok {
		return agentv1.JobReply{Key: req.Key, State: js.State, Duplicate: true}, nil
	}

	if !a.allowedImage(req.ArtifactRef) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed, "image is not on the whitelist")
	}
	images, err := a.d.Runtime.Images(ctx)
	if err != nil {
		return zero, a.engineErr("job", req.Key, err)
	}
	localImage, ok := imageID(images, req.ArtifactRef)
	if !ok {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotPresent, "image is not on this server")
	}
	list, err := a.d.Runtime.List(ctx, LabelManaged, "true")
	if err != nil {
		return zero, a.engineErr("job", req.Key, err)
	}
	for _, st := range list {
		if isJob(st) && st.Labels[LabelJob] == string(req.Kind) && st.Labels[LabelProduct] == req.Product && st.Labels[LabelJobKey] != req.Key &&
			a.jobStatusOf(st).State == agentv1.JobRunning {
			return zero, fail(errorsv1.CodeFailedPrecondition, ReasonJobInProgress, "another job of this product is running")
		}
	}
	// A job asks for the default memory and no capacity slot.
	a.admit.Lock()
	free, err := a.memoryFreeMB(list)
	a.admit.Unlock()
	if err != nil {
		return zero, a.internalErr("job", req.Key, err)
	}
	if a.cfg.DefaultMemoryMB > free {
		return zero, fail(errorsv1.CodeResourceExhausted, ReasonNoMemory, "not enough free memory")
	}

	env, err := a.jobEnv(req)
	if err != nil {
		return zero, a.internalErr("job", req.Key, err)
	}
	timeout := req.TimeoutSeconds
	if timeout == 0 {
		timeout = agentv1.JobDefaultTimeoutSeconds
	}
	spec := runtime.Spec{
		Name:  name,
		Image: localImage,
		Env:   env,
		Labels: map[string]string{
			LabelManaged:     "true",
			LabelJob:         string(req.Kind),
			LabelJobKey:      req.Key,
			LabelJobTimeout:  strconv.Itoa(timeout),
			LabelProduct:     req.Product,
			LabelVersion:     req.Version,
			LabelArtifactRef: req.ArtifactRef,
		},
		User:        a.cfg.User,
		MemoryBytes: a.cfg.DefaultMemoryMB * mib,
		NanoCPUs:    int64(a.cfg.CPUs * 1e9),
		PidsLimit:   a.cfg.PidsLimit,
		Network:     a.cfg.Network,
		Cmd:         []string{productv1.MigrateArg},
		OneShot:     true,
		NoData:      true,
		StopTimeout: 5 * time.Second,
	}
	id, err := a.d.Runtime.Create(ctx, spec)
	if err == nil {
		err = a.d.Runtime.Start(ctx, id)
		if err != nil {
			_ = a.d.Runtime.Remove(ctx, id)
		}
	}
	if err != nil {
		// A timeout says nothing about what the engine did: found on devstack,
		// a create that timed out had made the container, which ran and
		// succeeded, while this agent had recorded start_failed. So a context
		// error is "try again" (the retry finds the container by its name and
		// answers Duplicate), never a verdict.
		if unavailable(err) || interrupted(ctx, err) || errors.Is(err, context.DeadlineExceeded) {
			return zero, a.engineErr("job", req.Key, err)
		}
		a.log.Warn("job: the engine could not start it", "key", req.Key, "err", err)
		a.jobFails[req.Key] = agentv1.JobStatus{
			Key: req.Key, Kind: req.Kind, Product: req.Product, Version: req.Version, ArtifactRef: req.ArtifactRef,
			State: agentv1.JobFailed, Reason: agentv1.JobReasonStartFailed,
			StartedAt: a.d.Now().UTC(), FinishedAt: a.d.Now().UTC(),
		}
		return agentv1.JobReply{Key: req.Key, State: agentv1.JobFailed}, nil
	}
	a.log.Info("job accepted", "key", req.Key, "kind", string(req.Kind), "product", req.Product, "version", req.Version)
	return agentv1.JobReply{Key: req.Key, State: agentv1.JobRunning}, nil
}

func (a *Agent) jobFail(key string) (agentv1.JobStatus, bool) {
	js, ok := a.jobFails[key]
	return js, ok
}

// jobEnv layers base.env and <product>.env as for an instance, then
// <product>.migrate.env, which only a job reads; it may set the two migrate
// variables that are reserved against every other file. The job's identity
// comes last.
func (a *Agent) jobEnv(req agentv1.JobRequest) ([]string, error) {
	merged, err := a.fileEnv(req.Product)
	if err != nil {
		return nil, err
	}
	if a.cfg.EnvDir != "" {
		name := req.Product + ".migrate.env"
		kv, err := envfile.Parse(filepath.Join(a.cfg.EnvDir, name))
		if err != nil {
			return nil, err
		}
		for k, v := range kv {
			if reservedEnv[k] && k != productv1.EnvMigrateDSN && k != productv1.EnvMigrateLockTimeout {
				a.log.Warn("env file tries to set a reserved variable; ignored", "file", name, "key", k)
				continue
			}
			merged[k] = v
		}
	}
	merged[productv1.EnvProduct] = req.Product
	merged[productv1.EnvVersion] = req.Version
	merged[productv1.EnvJob] = productv1.MigrateArg
	// A job is not an instance: no identity, neither a per-instance one
	// nor a shared seed left in base.env.
	return stripIdentity(sortedEnv(merged)), nil
}

// jobStatusOf derives a job's state from its container: the container is the
// only record, so a restarted agent reports the same thing (UPGRADE.md §4.6).
func (a *Agent) jobStatusOf(st runtime.State) agentv1.JobStatus {
	timeout, _ := strconv.Atoi(st.Labels[LabelJobTimeout])
	out := agentv1.JobStatus{
		Key: st.Labels[LabelJobKey], Kind: agentv1.JobKind(st.Labels[LabelJob]),
		Product: st.Labels[LabelProduct], Version: st.Labels[LabelVersion], ArtifactRef: st.Labels[LabelArtifactRef],
		StartedAt: st.StartedAt, FinishedAt: st.FinishedAt,
	}
	switch st.Status {
	case "created", "running", "restarting", "paused":
		out.State = agentv1.JobRunning
		out.FinishedAt = time.Time{}
	case "exited":
		out.State, out.Reason = agentv1.JobFailed, a.jobReason(st, timeout)
		if st.ExitCode == productv1.ExitOK {
			out.State, out.Reason = agentv1.JobSucceeded, ""
		}
	default: // dead, removing
		out.State, out.Reason = agentv1.JobFailed, agentv1.JobReasonKilled
	}
	return out
}

// jobReason maps a failed exit to the contract's vocabulary. A job that ended
// badly after its whole allowance is "timeout": the agent kills at the
// allowance, so no job can legitimately fail later, and what the process
// reported while being killed varies (137 if it ignored SIGTERM, 2 or 143 if
// it did not). The container records when it started and finished, so no
// memory of having killed it is needed.
func (a *Agent) jobReason(st runtime.State, timeoutSeconds int) string {
	switch {
	case timeoutSeconds > 0 && !st.StartedAt.IsZero() && st.FinishedAt.Sub(st.StartedAt) >= time.Duration(timeoutSeconds)*time.Second:
		return agentv1.JobReasonTimeout
	case st.ExitCode == productv1.ExitConfigInvalid:
		return agentv1.JobReasonConfigInvalid
	case st.ExitCode == productv1.ExitMigrateBusy:
		return agentv1.JobReasonLocked
	case st.OOMKilled, st.ExitCode == exitKilled, st.ExitCode == exitTerminated:
		return agentv1.JobReasonKilled
	}
	return agentv1.JobReasonMigrateFailed
}

// jobPass supervises the job containers of one Tick and returns their
// statuses for the heartbeat: it starts one that was made and never started,
// kills one past its allowance, and removes finished ones after
// JobRetention.
func (a *Agent) jobPass(ctx context.Context, jobs []runtime.State) []agentv1.JobStatus {
	now := a.d.Now()
	var out []agentv1.JobStatus
	for _, st := range jobs {
		timeout, _ := strconv.Atoi(st.Labels[LabelJobTimeout])
		if st.Status == "created" {
			if err := a.d.Runtime.Start(ctx, st.ID); err != nil {
				a.log.Warn("job: start failed", "key", st.Labels[LabelJobKey], "err", err)
			} else {
				st.Status, st.StartedAt = "running", now
			}
		}
		if st.Status == "running" && timeout > 0 && !st.StartedAt.IsZero() && now.Sub(st.StartedAt) >= time.Duration(timeout)*time.Second {
			a.log.Warn("job: past its allowance; killing", "key", st.Labels[LabelJobKey])
			if err := a.d.Runtime.Stop(ctx, st.ID, 0); err != nil && !errors.Is(err, runtime.ErrNotFound) {
				a.log.Warn("job: kill failed", "key", st.Labels[LabelJobKey], "err", err)
			}
			if again, err := a.d.Runtime.Inspect(ctx, st.ID); err == nil {
				st = again
			}
		}
		js := a.jobStatusOf(st)
		if js.State != agentv1.JobRunning && !js.FinishedAt.IsZero() && now.Sub(js.FinishedAt) >= a.cfg.JobRetention {
			if err := a.d.Runtime.Remove(ctx, st.ID); err != nil && !errors.Is(err, runtime.ErrNotFound) {
				a.log.Warn("job: reaping failed", "key", js.Key, "err", err)
			} else {
				continue
			}
		}
		out = append(out, js)
	}
	a.jmu.Lock()
	for key, js := range a.jobFails {
		if now.Sub(js.FinishedAt) >= a.cfg.JobRetention {
			delete(a.jobFails, key)
			continue
		}
		out = append(out, js)
	}
	a.jmu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].Key < out[j].Key
	})
	return out
}
