package linkv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Ops of v1.
const (
	// OpMemberCheck asks whether a user is in a chat. Body CheckBody, answer CheckResult.
	OpMemberCheck = "member.check"
	// OpMemberChannels lists the chats the answerer can check. Body empty
	// object, answer ChannelsResult.
	OpMemberChannels = "member.channels"
)

// State is the four answers about one user in one chat.
type State string

// States. Only StateMember and (when the channel accepts join requests)
// StateRequested let a user pass; StateUnknown never does.
const (
	StateMember    State = "member"
	StateRequested State = "requested"
	StateAbsent    State = "absent"
	StateUnknown   State = "unknown"
)

// Valid reports whether s is one of the four.
func (s State) Valid() bool {
	switch s {
	case StateMember, StateRequested, StateAbsent, StateUnknown:
		return true
	}
	return false
}

// CheckBody is the body of OpMemberCheck.
type CheckBody struct {
	ChatID int64 `json:"chat_id"`
	UserID int64 `json:"user_id"`
}

// Validate refuses a question that cannot be about a user in a channel or group.
func (b CheckBody) Validate() error {
	if b.ChatID >= 0 || b.UserID <= 0 {
		return fmt.Errorf("%w: chat_id must be a chat (negative) and user_id a user (positive)", ErrBadBody)
	}
	return nil
}

// CheckResult answers OpMemberCheck.
type CheckResult struct {
	State     State `json:"state"`
	Pass      bool  `json:"pass"`       // the answerer's decision: may this user through
	CheckedAt int64 `json:"checked_at"` // unix milliseconds, when Telegram was last asked
}

// Validate refuses an answer that lets someone pass without being in or
// having asked: a client trusts Pass, so a bad Pass must never reach it.
func (r CheckResult) Validate() error {
	switch {
	case !r.State.Valid():
		return fmt.Errorf("%w: unknown state", ErrBadBody)
	case r.Pass && (r.State == StateAbsent || r.State == StateUnknown):
		return fmt.Errorf("%w: %s cannot pass", ErrBadBody, r.State)
	}
	return nil
}

// Channel is one chat the answerer can check.
type Channel struct {
	ChatID          int64  `json:"chat_id"`
	Title           string `json:"title"`
	Username        string `json:"username"`
	URL             string `json:"url"`
	AcceptsRequests bool   `json:"accepts_requests"`
	OK              bool   `json:"ok"` // false while the bot has lost the rights it needs
}

// ChannelsResult answers OpMemberChannels.
type ChannelsResult struct {
	Channels []Channel `json:"channels"`
}

// EncodeBody marshals a body.
func EncodeBody(v any) ([]byte, error) {
	out, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadBody, err)
	}
	if len(out) > MaxBody {
		return nil, ErrTooLarge
	}
	return out, nil
}

// DecodeBody reads one JSON value into v and rejects anything after it.
// Unknown fields are accepted on purpose: a later v1 answer may add a field
// that an older client ignores.
func DecodeBody(data []byte, v any) error {
	if len(data) > MaxBody {
		return ErrTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrBadBody, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: data after the body", ErrBadBody)
	}
	return nil
}
