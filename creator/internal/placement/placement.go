// Package placement chooses which server a new instance goes on.
//
// Creator decides *where*; agentmanager does the work *there*. This package is
// therefore pure arithmetic over reported capacity — it starts nothing, talks
// to nothing, and can be reasoned about entirely from its inputs.
//
// The capacity numbers it works from are reported by the servers themselves and
// are always a little out of date. So placement is a proposal, not a promise:
// the instance may still fail to start, and the caller must handle that rather
// than assuming a successful choice means a successful deployment.
package placement

import (
	"fmt"
	"sort"
	"time"

	"github.com/mrjvadi/creator/internal/instance"
)

// Server is a machine that can host instances.
type Server struct {
	PlacementPaused bool

	// Tags are the operator's free-form labels (PACKAGES.md S1). A plan with
	// tags installs only on a server sharing one; RefuseUntagged keeps plans
	// without tags off this server (the zero value accepts them, which is how
	// every server behaved before tags existed).
	Tags           []string
	RefuseUntagged bool
	Role           string
	AgentCapacity  int

	// CapacityOverride is the operator's own number, when set; Capacity is
	// then equal to it. Nil means the agent's number is in force.
	CapacityOverride *int

	// Host facts from the last heartbeat. HostKnown is false for an agent
	// that does not report them (or one silent since): never guess then.
	HostKnown      bool
	MemTotalMB     int64
	MemAvailableMB int64
	CPUCount       int
	Load1, Load5   float64
	HostSeenAt     time.Time

	ID instance.ServerID

	// Region lets a plan or product pin its instances somewhere specific.
	Region string

	// Capacity is how many instances this server may hold. It is a policy
	// number set by an operator, not a measurement.
	Capacity int

	// Used is how many it currently holds.
	Used int

	// MemoryFreeMB is what the server last reported. Placement uses it as a
	// floor check, not as the primary ranking: a server with plenty of free
	// memory but no capacity slots is still full, because capacity is the
	// number an operator chose deliberately.
	MemoryFreeMB int64

	// Images are the artifact references the server holds. agentmanager never
	// pulls, so a server without the image cannot start the instance however
	// much room it has.
	Images []string

	// Draining servers take no new instances. Existing ones keep running —
	// draining is how a machine is emptied gradually before maintenance.
	Draining bool

	// LastSeen is when this server last reported. One that has gone quiet is
	// not placed on: it may already be down.
	LastSeen time.Time
}

// Free reports how many more instances the server may take.
func (s Server) Free() int {
	free := s.Capacity - s.Used
	if free < 0 {
		return 0
	}
	return free
}

// Requirements describe what an instance needs from its host.
type Requirements struct {
	Free bool

	// Tags are the plan's server tags (S2): empty means only servers that
	// accept untagged plans.
	Tags []string
	// Region, when set, restricts placement to servers in it.
	Region string

	// MemoryMB is what the instance needs. Zero means "no explicit need",
	// which still consumes a capacity slot.
	MemoryMB int64

	// ArtifactRef, when set, restricts placement to servers that hold that
	// image. Empty means no image requirement.
	ArtifactRef string
}

// ErrNoCapacity reports that nothing could host the instance.
type ErrNoCapacity struct {
	// Considered is how many servers were looked at, and Reasons says why each
	// was rejected. An operator debugging a stuck queue needs to know whether
	// the fleet is full, draining, or simply not reporting.
	Considered int
	Reasons    map[instance.ServerID]string
}

func (e *ErrNoCapacity) Error() string {
	return fmt.Sprintf("placement: none of the %d server(s) could take the instance", e.Considered)
}

// Choose picks the server for a new instance.
//
// The rule is least-loaded-first, by free slots: spreading instances keeps one
// server's failure from taking a disproportionate share of the fleet with it.
// Ties break on the server id so the choice is deterministic — the same inputs
// always give the same answer, which is what makes this testable and makes a
// placement decision reproducible when someone asks why it went there.
func Choose(servers []Server, req Requirements, now time.Time, maxSilence time.Duration) (Server, error) {
	reasons := make(map[instance.ServerID]string, len(servers))
	var eligible []Server

	for _, s := range servers {
		if why := ineligible(s, req, now, maxSilence); why != "" {
			reasons[s.ID] = why
		} else {
			eligible = append(eligible, s)
		}
	}

	if len(eligible) == 0 {
		return Server{}, &ErrNoCapacity{Considered: len(servers), Reasons: reasons}
	}

	sort.Slice(eligible, func(i, j int) bool {
		dedicated := func(s Server) bool { return s.Role == "free" || s.Role == "paid" }
		if dedicated(eligible[i]) != dedicated(eligible[j]) {
			return dedicated(eligible[i])
		}
		if eligible[i].Free() != eligible[j].Free() {
			return eligible[i].Free() > eligible[j].Free()
		}
		return eligible[i].ID < eligible[j].ID
	})
	return eligible[0], nil
}

func holds(images []string, ref string) bool {
	for _, img := range images {
		if img == ref {
			return true
		}
	}
	return false
}

// Utilisation reports how full the fleet is, as used slots over total capacity
// on servers that are actually available. Draining and silent servers are left
// out: counting capacity nothing can be placed on would report a fleet as
// healthy while every placement fails.
func Utilisation(servers []Server, now time.Time, maxSilence time.Duration) (used, capacity int) {
	for _, s := range servers {
		if s.Draining || s.LastSeen.IsZero() || now.Sub(s.LastSeen) > maxSilence {
			continue
		}
		used += s.Used
		capacity += s.Capacity
	}
	return used, capacity
}

// TagsFit reports the S2 rule alone (no capacity, no liveness): whether a
// server carries a tag the plan wants, or accepts untagged plans.
func TagsFit(s Server, want []string) bool { return tagsFit(s, want) }

// tagsFit is the S2 rule: a tagged plan needs a server sharing at least one of
// its tags; an untagged plan needs a server that accepts untagged plans.
func tagsFit(s Server, want []string) bool {
	if len(want) == 0 {
		return !s.RefuseUntagged
	}
	for _, w := range want {
		for _, t := range s.Tags {
			if t == w {
				return true
			}
		}
	}
	return false
}

// ineligible says why a server cannot take the requirements right now, or ""
// when it can. Choose and FreeSlots share it so the shop window and the
// placement can never disagree.
func ineligible(s Server, req Requirements, now time.Time, maxSilence time.Duration) string {
	switch {
	case s.Role == "backup":
		return "reserved for backups"
	case s.Role == "free" && !req.Free || s.Role == "paid" && req.Free:
		return "reserved for a different plan type"
	case !tagsFit(s, req.Tags):
		return "its tags do not match the plan's"
	case s.Draining:
		return "draining"
	case req.Region != "" && s.Region != req.Region:
		return fmt.Sprintf("in region %q, wanted %q", s.Region, req.Region)
	case s.LastSeen.IsZero():
		return "has never reported"
	case now.Sub(s.LastSeen) > maxSilence:
		return fmt.Sprintf("last seen %s ago", now.Sub(s.LastSeen).Round(time.Second))
	case req.ArtifactRef != "" && !holds(s.Images, req.ArtifactRef):
		return fmt.Sprintf("does not hold image %q", req.ArtifactRef)
	case s.Free() <= 0:
		return fmt.Sprintf("full: %d of %d slots used", s.Used, s.Capacity)
	case req.MemoryMB > 0 && s.MemoryFreeMB < req.MemoryMB:
		return fmt.Sprintf("%d MB free, needs %d MB", s.MemoryFreeMB, req.MemoryMB)
	default:
		return ""
	}
}

// FreeSlots is how many more instances the servers that fit req could take
// right now: the "free / total" the operator sees per tag and per plan, and the
// number a shop window checks before showing "full".
func FreeSlots(servers []Server, req Requirements, now time.Time, maxSilence time.Duration) (free, total int, fits int) {
	for _, s := range servers {
		empty := s
		empty.Used = 0
		if ineligible(empty, req, now, maxSilence) != "" {
			continue // would not take it even when empty: not part of the pool
		}
		fits++
		total += s.Capacity
		free += s.Free()
	}
	return free, total, fits
}

// TagSlots is free and total slots per server tag, over servers that are up
// and not reserved (S5). A server with several tags counts under each.
func TagSlots(servers []Server, now time.Time, maxSilence time.Duration) map[string][2]int {
	out := map[string][2]int{}
	for _, s := range servers {
		if s.Role == "backup" || s.Draining || s.LastSeen.IsZero() || now.Sub(s.LastSeen) > maxSilence {
			continue
		}
		for _, t := range s.Tags {
			v := out[t]
			v[0] += s.Free()
			v[1] += s.Capacity
			out[t] = v
		}
	}
	return out
}
