// Package monitorv1 is the contract of the platform's monitoring: what
// monitord asks an agent about its containers, and what the operator panel
// asks monitord.
//
// # Subjects
//
//	svc.v1.agent.<server>.observe   ObserveRequest → ObserveReply (agentd answers)
//	svc.v1.monitor.<operation>      see api.go (monitord answers)
//
// Observation is a pull: monitord names the position it has already recorded
// for each container and the agent answers with what came after. The position
// lives in monitord's database and moves in the same transaction that counts
// the errors, so a restart of either side neither counts a line twice nor
// loses one that the engine still holds.
//
// Everything a LogEvent carries has been scrubbed of secrets and personal data
// by the agent, before it left the machine.
package monitorv1

import (
	"fmt"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
)

// ObserveCommand is the last token of the observe subject. It is not one of
// the agent's commands: it changes nothing, and it is monitord's alone.
const ObserveCommand = "observe"

// ObserveQueue is the agent's queue group on the observe subject.
const ObserveQueue = agentv1.SubjQueue

// ObserveSubject names the observe subject of one server.
func ObserveSubject(server string) string {
	return agentv1.Subject(server, ObserveCommand)
}

// ObserveRequest asks one agent for the state of the platform's containers on
// its server and the error lines written since the given marks.
type ObserveRequest struct {
	Caller agentv1.Caller `json:"caller"`

	// Logs asks for error lines. False asks for states only.
	Logs bool `json:"logs"`

	// Marks is, per container name, the time of the last log line already
	// recorded. A container without a mark is read from a short while back.
	Marks map[string]time.Time `json:"marks,omitempty"`
}

// Validate checks the request.
func (r ObserveRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if len(r.Marks) > MaxMarks {
		return fmt.Errorf("monitorv1: at most %d marks", MaxMarks)
	}
	return nil
}

// MaxMarks bounds the marks of one request.
const MaxMarks = 2000

// Container kinds.
const (
	// KindPlatform is a central service of the platform.
	KindPlatform = "platform"
	// KindInstance is a customer's product instance on this agent.
	KindInstance = "instance"
)

// ObserveReply is one look at one server.
type ObserveReply struct {
	Server     string      `json:"server"`
	At         time.Time   `json:"at"`
	Disk       Disk        `json:"disk"`
	Containers []Container `json:"containers"`

	// More says log lines were left unread because of the reply's limits:
	// asking again with the new marks returns them.
	More bool `json:"more,omitempty"`
}

// Disk is the file system holding the instances' data. Zero total means the
// agent could not read it.
type Disk struct {
	TotalMB int64 `json:"total_mb,omitempty"`
	FreeMB  int64 `json:"free_mb,omitempty"`
}

// Container is one platform or instance container.
type Container struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Instance string `json:"instance,omitempty"`
	Product  string `json:"product,omitempty"`
	Version  string `json:"version,omitempty"`

	// State is the engine's word: running, restarting, exited, ...
	State      string    `json:"state"`
	ExitCode   int       `json:"exit_code,omitempty"`
	OOMKilled  bool      `json:"oom_killed,omitempty"`
	Restarts   int       `json:"restarts,omitempty"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`

	// Users is the instance's own user count from its health reply, absent
	// when it does not tell.
	Users *int `json:"users,omitempty"`

	// Mark is what to send back next time.
	Mark time.Time `json:"mark,omitzero"`
	// Skipped says lines older than the agent is willing to read were passed
	// over.
	Skipped bool       `json:"skipped,omitempty"`
	Events  []LogEvent `json:"events,omitempty"`
}

// Event kinds.
const (
	EventError = "error"
	EventPanic = "panic"
)

// LogEvent is one distinct error, with how often it appeared in this reply's
// window.
type LogEvent struct {
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
	Error   string    `json:"error,omitempty"`
	Code    string    `json:"code,omitempty"`
	Stack   string    `json:"stack,omitempty"`
	Count   int       `json:"count"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
}
