package agent

import (
	"errors"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// Reasons the agent attaches to an error (DESIGN.md §11). They are the
// machine-readable half of the error; callers match on these, never on text.
const (
	ReasonWrongServer         = "wrong_server"
	ReasonImageNotAllowed     = "image_not_allowed"
	ReasonImageNotPresent     = "image_not_present"
	ReasonDraining            = "draining"
	ReasonNoRestrictedNetwork = "no_restricted_network"
	ReasonNoCapacity          = "no_capacity"
	ReasonNoMemory            = "no_memory"
	ReasonInstanceGone        = "instance_gone"
	ReasonOtherKey            = "other_key"
	ReasonNotFound            = "not_found"
	ReasonReconfiguring       = "reconfigure_in_progress"

	ReasonUpgradeInProgress = "upgrade_in_progress"
	ReasonJobInProgress     = "job_in_progress"
)

// Reasons an instance reports in InstanceStatus.Reason. A fixed vocabulary,
// never a log line (G-35).
const (
	StatusConfigInvalid = "config_invalid"
	StatusUnsupported   = "unsupported"
	StatusCrashLoop     = "crash_loop"
	StatusUnhealthy     = "unhealthy"
	StatusDead          = "dead"
	StatusPaused        = "paused"
	StatusReconfigFail  = "reconfigure_failed"
)

func fail(code errorsv1.Code, reason, msg string) *errorsv1.Error {
	e := errorsv1.New(code, msg)
	if reason != "" {
		e = e.WithReason(reason)
	}
	return e
}

// fromAuth maps the authorizer's refusals.
func fromAuth(err error) error {
	switch {
	case errors.Is(err, auth.ErrNotAllowed):
		return errorsv1.New(errorsv1.CodePermissionDenied, "caller may not command this agent")
	default:
		return errorsv1.New(errorsv1.CodeUnauthenticated, "caller not authenticated")
	}
}

// fromRuntime maps an engine failure. Detail stays in the wrapped cause,
// which is logged locally and never serialized.
func fromRuntime(err error) error {
	if errors.Is(err, runtime.ErrUnavailable) {
		return errorsv1.Wrap(errorsv1.CodeUnavailable, "container engine unavailable", err)
	}
	return errorsv1.Wrap(errorsv1.CodeInternal, "internal error", err)
}

func internal(err error) error {
	return errorsv1.Wrap(errorsv1.CodeInternal, "internal error", err)
}
