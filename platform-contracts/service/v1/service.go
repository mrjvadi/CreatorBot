// Package servicev1 defines service identity and the health probe every
// service answers. See rules PC-02 and G-63.
//
// This package has no dependency outside the standard library and performs no
// I/O.
package servicev1

import (
	"fmt"
	"strings"
	"time"
)

// Identity is how a service names itself in logs, envelopes and probe replies.
type Identity struct {
	// Name is the stable service name, lowercase and hyphenated, e.g. "wallet".
	// It is the same string that appears in a subject.
	Name string `json:"name"`

	// Version is the build version of the running binary.
	Version string `json:"version"`

	// Instance distinguishes one replica from another. Every service runs
	// horizontally scaled (G-21), so a probe reply without this is ambiguous.
	Instance string `json:"instance"`
}

// Validate reports whether the identity is usable.
func (i Identity) Validate() error {
	switch {
	case i.Name == "":
		return fmt.Errorf("service identity: name is required")
	case i.Name != strings.ToLower(i.Name):
		return fmt.Errorf("service identity: name %q must be lowercase", i.Name)
	case strings.ContainsAny(i.Name, " ._"):
		return fmt.Errorf("service identity: name %q must not contain spaces, dots or underscores", i.Name)
	case i.Instance == "":
		return fmt.Errorf("service identity: instance is required")
	}
	return nil
}

func (i Identity) String() string {
	return fmt.Sprintf("%s/%s@%s", i.Name, i.Version, i.Instance)
}

// Status is the coarse health of a service.
type Status string

const (
	// StatusOK — serving normally.
	StatusOK Status = "ok"

	// StatusDegraded — serving, but a dependency is impaired. A load balancer
	// should keep sending traffic; an operator should look.
	StatusDegraded Status = "degraded"

	// StatusDown — not serving.
	StatusDown Status = "down"
)

// HealthRequest is the probe. It is deliberately empty: a probe must stay the
// cheapest call a service answers, so that using it for liveness costs nothing.
type HealthRequest struct{}

// HealthReply is what a probe returns.
type HealthReply struct {
	Service   Identity  `json:"service"`
	Status    Status    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`

	// Uptime since process start.
	Uptime time.Duration `json:"uptime_ns"`

	// Dependencies reports each downstream the service needs, keyed by name.
	// A service is Degraded when any non-critical dependency is not OK, and
	// Down when a critical one is not.
	Dependencies map[string]DependencyHealth `json:"dependencies,omitempty"`
}

// DependencyHealth is the state of one downstream.
type DependencyHealth struct {
	Status Status `json:"status"`

	// Critical marks a dependency the service cannot serve without.
	Critical bool `json:"critical"`

	// LatencyMS is the last observed round trip, when measured.
	LatencyMS int64 `json:"latency_ms,omitempty"`

	// Message explains a non-OK status. It must not carry a connection string,
	// credential or any other secret (G-35).
	Message string `json:"message,omitempty"`
}

// Derive computes the overall status from the dependency map: Down if any
// critical dependency is not OK, Degraded if any other is not OK, else OK.
func Derive(deps map[string]DependencyHealth) Status {
	overall := StatusOK
	for _, d := range deps {
		if d.Status == StatusOK {
			continue
		}
		if d.Critical {
			return StatusDown
		}
		overall = StatusDegraded
	}
	return overall
}

// HealthSubject returns the probe subject for a service, following the
// ecosystem convention svc.v1.<service>.<endpoint> (G-12).
func HealthSubject(service string) string {
	return fmt.Sprintf("svc.v1.%s.health", service)
}
