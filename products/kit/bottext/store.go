package bottext

import (
	"context"
	"errors"
	"time"
)

// HistoryKept is how many versions of a key are kept.
const HistoryKept = 20

// ErrVersion: someone saved since the version the caller read.
var ErrVersion = errors.New("bottext: changed since it was read")

// Override is what an owner changed for one key.
type Override struct {
	// Value is the text or label; nil means the declared default.
	Value *string `json:"value"`
	// Hidden hides a button.
	Hidden bool `json:"hidden"`
}

func (o Override) zero() bool { return o.Value == nil && !o.Hidden }

// Snapshot is every override and the version they are at.
type Snapshot struct {
	Version   int64
	Overrides map[string]Override
}

// Revision is one saved state of a key.
type Revision struct {
	ID    int64     `json:"id"`
	Actor int64     `json:"actor"`
	At    time.Time `json:"at"`
	Override
}

// Failure is the last time an override could not be sent.
type Failure struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Store keeps one bot instance's overrides.
type Store interface {
	// Load returns the overrides in force.
	Load(ctx context.Context) (Snapshot, error)
	// Save applies changes atomically if the stored version still is version,
	// else ErrVersion. A change that says nothing (no value, not hidden)
	// removes the override. It records history and forgets the keys' failures.
	Save(ctx context.Context, actor, version int64, changes map[string]Override) (Snapshot, error)
	// History lists a key's revisions, newest first.
	History(ctx context.Context, key string) ([]Revision, error)
	// RecordFailure keeps the last failure of a key.
	RecordFailure(ctx context.Context, key, reason string) error
	// Failures lists the keys that failed since they were last saved.
	Failures(ctx context.Context) (map[string]Failure, error)
}
