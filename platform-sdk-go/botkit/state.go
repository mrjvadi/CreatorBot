package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// DefaultStateTTL is how long a half-finished flow waits for the next step.
const DefaultStateTTL = 15 * time.Minute

// ErrExpired means the flow, or the token, the user is acting on is gone:
// expired, already used, or never there. A handler returns it as is and the
// bot tells the user politely to start over (Messages.Expired) instead of
// acting on stale input.
var ErrExpired = errors.New("botkit: flow expired")

// Flow is one user's conversation state: which flow they are in and its data.
type Flow struct {
	Name string          `json:"n"`
	Data json.RawMessage `json:"d,omitempty"`
}

// Decode reads the flow's data into v.
func (f Flow) Decode(v any) error {
	if len(f.Data) == 0 {
		return nil
	}
	return json.Unmarshal(f.Data, v)
}

// States keeps one Flow per (bot, user).
type States struct {
	store Store
	bot   string
	ttl   time.Duration
}

// NewStates builds the state keeper. ttl <= 0 means DefaultStateTTL.
func NewStates(store Store, bot string, ttl time.Duration) *States {
	if ttl <= 0 {
		ttl = DefaultStateTTL
	}
	return &States{store: store, bot: bot, ttl: ttl}
}

func (s *States) key(user int64) string { return "flow:" + s.bot + ":" + strconv.FormatInt(user, 10) }

// Set replaces the user's flow and restarts its TTL.
func (s *States) Set(ctx context.Context, user int64, name string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("botkit: encode flow: %w", err)
	}
	b, _ := json.Marshal(Flow{Name: name, Data: raw})
	return s.store.Set(ctx, s.key(user), b, s.ttl)
}

// Get reads the flow without consuming it (a text step that may repeat).
// A missing or expired flow is ErrExpired.
func (s *States) Get(ctx context.Context, user int64) (Flow, error) {
	b, err := s.store.Get(ctx, s.key(user))
	return decodeFlow(b, err)
}

// Take reads and clears the flow atomically. Use it for the step that moves
// money: of two concurrent presses of Confirm exactly one gets the flow, the
// other gets ErrExpired.
func (s *States) Take(ctx context.Context, user int64) (Flow, error) {
	b, err := s.store.GetDel(ctx, s.key(user))
	return decodeFlow(b, err)
}

// Clear drops the flow.
func (s *States) Clear(ctx context.Context, user int64) error {
	return s.store.Del(ctx, s.key(user))
}

func decodeFlow(b []byte, err error) (Flow, error) {
	if errors.Is(err, ErrNotFound) {
		return Flow{}, ErrExpired
	}
	if err != nil {
		return Flow{}, err
	}
	var f Flow
	if err := json.Unmarshal(b, &f); err != nil {
		return Flow{}, ErrExpired // unreadable state is stale state
	}
	return f, nil
}
