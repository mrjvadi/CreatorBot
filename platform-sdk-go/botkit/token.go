package botkit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// DefaultTokenTTL is how long a confirm button stays valid.
const DefaultTokenTTL = 10 * time.Minute

// ErrWrongUser is a token presented by someone other than the person it was
// issued to. The token is NOT consumed: the owner can still use it.
var ErrWrongUser = errors.New("botkit: token belongs to another user")

// Tokens keeps action payloads server side. Telegram's callback_data is 64
// bytes and a modified client can send anything, so the button carries only a
// short random token; what it stands for, and who it is for, never leaves the
// server.
type Tokens struct {
	store Store
	bot   string
	ttl   time.Duration
}

// NewTokens builds the token keeper. ttl <= 0 means DefaultTokenTTL.
func NewTokens(store Store, bot string, ttl time.Duration) *Tokens {
	if ttl <= 0 {
		ttl = DefaultTokenTTL
	}
	return &Tokens{store: store, bot: bot, ttl: ttl}
}

type tokenRec struct {
	User    int64           `json:"u"`
	Action  string          `json:"a"`
	Payload json.RawMessage `json:"p,omitempty"`
}

func (t *Tokens) key(tok string) string { return "tok:" + t.bot + ":" + tok }

// Issue stores payload for user under action and returns the token to put in
// the callback (use Data to build the full callback_data).
func (t *Tokens) Issue(ctx context.Context, user int64, action string, payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("botkit: encode token payload: %w", err)
	}
	var rnd [12]byte // 96 bits
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("botkit: random: %w", err)
	}
	tok := base64.RawURLEncoding.EncodeToString(rnd[:]) // 16 chars
	rec, _ := json.Marshal(tokenRec{User: user, Action: action, Payload: raw})
	if err := t.store.Set(ctx, t.key(tok), rec, t.ttl); err != nil {
		return "", err
	}
	return tok, nil
}

// Redemption is a consumed token.
type Redemption struct {
	Token  string
	User   int64
	Action string
	// Key is the idempotency key for the command this token stands for. It is
	// derived from the token, so the same token always yields the same key:
	// a retry after a timeout replays the same command instead of making a new
	// one.
	Key     string
	payload json.RawMessage
}

// Decode reads the stored payload into v.
func (r Redemption) Decode(v any) error {
	if len(r.payload) == 0 {
		return nil
	}
	return json.Unmarshal(r.payload, v)
}

// IdemKey is the idempotency key of a token.
func (t *Tokens) IdemKey(user int64, tok string) string {
	h := sha256.Sum256([]byte("botkit/idem/v1|" + t.bot + "|" + strconv.FormatInt(user, 10) + "|" + tok))
	return hex.EncodeToString(h[:16])
}

// Redeem consumes the token, once. Missing, expired or already used is
// ErrExpired; a token of another user is ErrWrongUser and stays valid.
func (t *Tokens) Redeem(ctx context.Context, user int64, tok string) (Redemption, error) {
	if tok == "" || len(tok) > 64 {
		return Redemption{}, ErrExpired
	}
	// Peek first so a stranger cannot burn somebody else's token. The GETDEL
	// below stays the single authority on who wins.
	peek, err := t.store.Get(ctx, t.key(tok))
	if errors.Is(err, ErrNotFound) {
		return Redemption{}, ErrExpired
	}
	if err != nil {
		return Redemption{}, err
	}
	var rec tokenRec
	if json.Unmarshal(peek, &rec) != nil {
		return Redemption{}, ErrExpired
	}
	if rec.User != user {
		return Redemption{}, ErrWrongUser
	}
	b, err := t.store.GetDel(ctx, t.key(tok))
	if errors.Is(err, ErrNotFound) {
		return Redemption{}, ErrExpired
	}
	if err != nil {
		return Redemption{}, err
	}
	if json.Unmarshal(b, &rec) != nil {
		return Redemption{}, ErrExpired
	}
	return Redemption{Token: tok, User: rec.User, Action: rec.Action, Key: t.IdemKey(rec.User, tok), payload: rec.Payload}, nil
}

// Restore gives a redeemed token back, for when the command's outcome is
// unknown (a timeout): the user presses the same button again, gets the same
// token and therefore the same idempotency key. Do not restore after a
// definite refusal.
func (t *Tokens) Restore(ctx context.Context, r Redemption) error {
	rec, _ := json.Marshal(tokenRec{User: r.User, Action: r.Action, Payload: r.payload})
	return t.store.Set(ctx, t.key(r.Token), rec, t.ttl)
}

// Data builds callback_data "prefix" + token and checks Telegram's 64-byte
// limit.
func Data(prefix, tok string) (string, error) {
	d := prefix + tok
	if len(d) > 64 {
		return "", fmt.Errorf("botkit: callback data is %d bytes, limit 64", len(d))
	}
	return d, nil
}
