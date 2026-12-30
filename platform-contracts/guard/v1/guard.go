// Package guardv1 is the ticket the guardian bot hands a user so the file bot
// (uploader) lets them through without any live link between the two bots.
//
// There is no NATS subject here: the ticket travels inside the Telegram start
// payload of a t.me link, and the two sides share only a pairing key.
//
//	producer:       guardian product (Sign)
//	consumers:      uploader product (Verify)
//	kind:           command (a signed, expiring claim carried in a start link)
//	version:        v1 (the "GT1" prefix is the version; a new format is "GT2")
//	timeout:        Claims.Expires; the guardian default is DefaultTTL
//	retry:          safe to re-press the guardian button for a fresh ticket
//	idempotency:    Claims.Nonce is unique per ticket; the verifier stores it
//	                until Expires and refuses a second use
//	authorization:  holding the pairing key (a secret shared by one customer's
//	                guardian and uploader). The key only lets a user past the
//	                guardian; it gives no access to any data.
//	correlation:    none; the nonce is the only identifier and is not secret
//
// # Format
//
//	GT1 <head:8> <tag:16> <slug:1..37>
//
// All of it is the Telegram start-payload alphabet (A-Z a-z 0-9 _ -), at most
// 64 characters. head is base64url of 6 bytes: expiry (uint32, unix seconds,
// big endian) and key id (uint16). tag is base64url of the first 12 bytes
// (96 bits) of HMAC-SHA256 over the version, head, the Telegram user id, the
// target and the slug. The slug is plain text, lower case, [a-z0-9_-].
//
// The target is the uploader's own bot username, lower case, known to the
// verifier and not transmitted: a ticket made for one uploader is worthless
// at another even if the owner pasted the same key into both.
//
// # Not colliding with a code
//
// An uploader code slug is lower case ([a-z0-9_-], up to 64), so "GT1" with an
// upper-case G and T can only be typed on purpose. The verifier must test
// HasPrefix(rawPayload, "GT1") on the payload as received, BEFORE lower-casing
// it as a slug, and should refuse to create a code whose slug starts with
// "gt1". A payload with the prefix that fails Verify is an error, never a code.
package guardv1

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Prefix starts every ticket.
const Prefix = "GT1"

// Sizes. MaxSlug is what is left of Telegram's 64 characters.
const (
	MaxPayload = 64
	headChars  = 8
	tagChars   = 16
	tagBytes   = 12                                              // 96 bits
	MaxSlug    = MaxPayload - len(Prefix) - headChars - tagChars // 37
	KeySize    = 32
	DefaultTTL = 10 * time.Minute
	MaxTTL     = time.Hour
)

// Errors a verifier tells apart.
var (
	ErrMalformed    = errors.New("guardv1: not a ticket")
	ErrBadSignature = errors.New("guardv1: bad signature")
	ErrExpired      = errors.New("guardv1: ticket expired")
	ErrUnknownKey   = errors.New("guardv1: unknown key id")
	ErrSlugTooLong  = fmt.Errorf("guardv1: the code is longer than %d characters", MaxSlug)
	ErrBadClaims    = errors.New("guardv1: invalid claims")
)

// Key is the pairing secret. Never log it.
type Key [KeySize]byte

// NewKey makes a random key.
func NewKey() (Key, error) {
	var k Key
	_, err := rand.Read(k[:])
	return k, err
}

// Claims is what a ticket says.
type Claims struct {
	KeyID   uint16
	Expires time.Time // second precision
	UserID  int64     // Telegram user the ticket is bound to
	Target  string    // uploader bot username (any case, no @)
	Slug    string    // the uploader code, lower case
	Nonce   string    // set by Sign/Verify: the tag, a replay id
}

// Header is what can be read without the key.
type Header struct {
	KeyID   uint16
	Expires time.Time
	Slug    string
}

// ValidSlug reports whether s fits a ticket.
func ValidSlug(s string) bool {
	if s == "" || len(s) > MaxSlug {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func normTarget(t string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "@"))
}

// HasPrefix reports whether a raw start payload is a ticket candidate.
func HasPrefix(payload string) bool { return strings.HasPrefix(payload, Prefix) }

func mac(key Key, head []byte, user int64, target, slug string) []byte {
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte("guardian-ticket/v1\x00"))
	m.Write(head)
	var u [8]byte
	binary.BigEndian.PutUint64(u[:], uint64(user))
	m.Write(u[:])
	m.Write([]byte{byte(len(target))})
	m.Write([]byte(target))
	m.Write([]byte(slug))
	return m.Sum(nil)[:tagBytes]
}

// Sign makes the start payload for c with key.
func Sign(key Key, c Claims) (string, error) {
	target := normTarget(c.Target)
	switch {
	case c.UserID == 0, target == "", len(target) > 64, c.Expires.IsZero():
		return "", ErrBadClaims
	case c.Expires.Unix() <= 0 || c.Expires.Unix() > 1<<32-1:
		return "", ErrBadClaims
	case !ValidSlug(c.Slug):
		if len(c.Slug) > MaxSlug {
			return "", ErrSlugTooLong
		}
		return "", ErrBadClaims
	}
	head := make([]byte, 6)
	binary.BigEndian.PutUint32(head, uint32(c.Expires.Unix()))
	binary.BigEndian.PutUint16(head[4:], c.KeyID)
	tag := mac(key, head, c.UserID, target, c.Slug)
	return Prefix + base64.RawURLEncoding.EncodeToString(head) + base64.RawURLEncoding.EncodeToString(tag) + c.Slug, nil
}

func split(payload string) (head, tag []byte, slug string, err error) {
	if len(payload) > MaxPayload || !strings.HasPrefix(payload, Prefix) || len(payload) < len(Prefix)+headChars+tagChars+1 {
		return nil, nil, "", ErrMalformed
	}
	rest := payload[len(Prefix):]
	head, e1 := base64.RawURLEncoding.Strict().DecodeString(rest[:headChars])
	tag, e2 := base64.RawURLEncoding.Strict().DecodeString(rest[headChars : headChars+tagChars])
	slug = rest[headChars+tagChars:]
	if e1 != nil || e2 != nil || len(head) != 6 || len(tag) != tagBytes || !ValidSlug(slug) {
		return nil, nil, "", ErrMalformed
	}
	return head, tag, slug, nil
}

// Parse reads a ticket without checking it, to find which key to use.
func Parse(payload string) (Header, error) {
	head, _, slug, err := split(payload)
	if err != nil {
		return Header{}, err
	}
	return Header{KeyID: binary.BigEndian.Uint16(head[4:]), Expires: time.Unix(int64(binary.BigEndian.Uint32(head)), 0), Slug: slug}, nil
}

// Verify checks payload for user at target. keys returns the key for an id
// (several may be valid at once during a rotation). The signature is checked
// before the expiry, so a forged ticket is never reported as merely expired.
func Verify(payload string, keys func(keyID uint16) (Key, bool), now time.Time, user int64, target string) (Claims, error) {
	head, tag, slug, err := split(payload)
	if err != nil {
		return Claims{}, err
	}
	id := binary.BigEndian.Uint16(head[4:])
	key, ok := keys(id)
	if !ok {
		return Claims{}, ErrUnknownKey
	}
	want := mac(key, head, user, normTarget(target), slug)
	if user == 0 || !hmac.Equal(want, tag) {
		return Claims{}, ErrBadSignature
	}
	exp := time.Unix(int64(binary.BigEndian.Uint32(head)), 0)
	if !now.Before(exp) {
		return Claims{}, ErrExpired
	}
	return Claims{KeyID: id, Expires: exp, UserID: user, Target: normTarget(target), Slug: slug, Nonce: base64.RawURLEncoding.EncodeToString(tag)}, nil
}

// ── pairing code ───────────────────────────────────────────────────────────

// Pairing is what the owner copies from the guardian's panel into the
// uploader: who to send users to for a ticket, and the key to check it with.
type Pairing struct {
	Guardian string // guardian bot username, no @
	KeyID    uint16
	Key      Key
}

// PairingPrefix starts every pairing code.
const PairingPrefix = "GP1"

// ErrBadPairing is a pairing code that is damaged or not one.
var ErrBadPairing = errors.New("guardv1: bad pairing code")

// Encode: GP1.<guardian>.<keyid>.<key base64url>.<check>, check being the
// first 4 bytes of SHA-256 of the rest, in hex, so a typo is caught before the
// key is stored. It is a secret: show it once, never log it.
func (p Pairing) Encode() string {
	body := PairingPrefix + "." + strings.ToLower(p.Guardian) + "." + strconv.Itoa(int(p.KeyID)) + "." + base64.RawURLEncoding.EncodeToString(p.Key[:])
	return body + "." + check(body)
}

func check(body string) string { s := sha256.Sum256([]byte(body)); return hex.EncodeToString(s[:4]) }

func validBotName(n string) bool {
	if len(n) < 5 || len(n) > 32 {
		return false
	}
	for i := 0; i < len(n); i++ {
		c := n[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// ParsePairing decodes and checks a pairing code (surrounding spaces ok).
func ParsePairing(s string) (Pairing, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 5 || parts[0] != PairingPrefix {
		return Pairing{}, ErrBadPairing
	}
	if check(strings.Join(parts[:4], ".")) != parts[4] {
		return Pairing{}, ErrBadPairing
	}
	name := strings.ToLower(strings.TrimPrefix(parts[1], "@"))
	id, err := strconv.ParseUint(parts[2], 10, 16)
	kb, err2 := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if !validBotName(name) || err != nil || err2 != nil || len(kb) != KeySize {
		return Pairing{}, ErrBadPairing
	}
	p := Pairing{Guardian: name, KeyID: uint16(id)}
	copy(p.Key[:], kb)
	return p, nil
}
