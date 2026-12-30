package linkv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Blob is raw bytes that travel as one strict base64 string (URL-safe, no
// padding, no whitespace), so the bytes a MAC covers are exactly the bytes
// that were sent.
type Blob []byte

// MarshalJSON writes the base64 string.
func (b Blob) MarshalJSON() ([]byte, error) {
	return json.Marshal(b64().EncodeToString(b))
}

// UnmarshalJSON reads a base64 string and nothing else.
func (b *Blob) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("%w: blob is not a string", ErrMalformed)
	}
	// The decoder silently skips CR and LF, so the same bytes could be spelled
	// many ways; refuse them.
	raw, err := b64().DecodeString(s)
	if err != nil || strings.ContainsAny(s, "\r\n") {
		return fmt.Errorf("%w: blob is not base64", ErrMalformed)
	}
	*b = raw
	return nil
}

// Request is one question from a bot to its paired bot.
type Request struct {
	V        int    `json:"v"`
	From     string `json:"from"`     // asker's address
	To       string `json:"to"`       // answerer's address
	KeyID    uint16 `json:"key_id"`   // which pairing key signed this
	Nonce    Blob   `json:"nonce"`    // NonceSize random bytes, unique per request
	At       int64  `json:"at"`       // unix milliseconds on the asker's clock
	Op       string `json:"op"`       // e.g. OpMemberCheck
	Username string `json:"username"` // asker's current @username, without @
	Body     Blob   `json:"body"`     // op-specific JSON, exact bytes
	MAC      Blob   `json:"mac"`
}

// Reply is the answer. It has no address: it travels on the request's reply
// subject and is bound to the request by Nonce and by the MAC.
type Reply struct {
	V        int    `json:"v"`
	Nonce    Blob   `json:"nonce"` // the request's nonce
	At       int64  `json:"at"`    // unix milliseconds on the answerer's clock
	OK       bool   `json:"ok"`
	Code     string `json:"code"`     // short machine word when !OK
	Username string `json:"username"` // answerer's current @username
	Body     Blob   `json:"body"`
	MAC      Blob   `json:"mac"`
}

// NewRequest builds an unsigned request. Time and nonce are parameters so the
// package stays pure.
func NewRequest(from, to string, keyID uint16, op, username string, body []byte, nonce [NonceSize]byte, now time.Time) Request {
	return Request{
		V: Version, From: from, To: to, KeyID: keyID, Nonce: nonce[:],
		At: now.UnixMilli(), Op: op, Username: username, Body: body,
	}
}

// Subject is where the request goes.
func (r Request) Subject() string { return Subject(r.To, r.Op) }

// NewReply builds an unsigned reply to req.
func NewReply(req Request, ok bool, code, username string, body []byte, now time.Time) Reply {
	return Reply{V: Version, Nonce: req.Nonce, At: now.UnixMilli(), OK: ok, Code: code, Username: username, Body: body}
}

func validUsername(s string) bool {
	if len(s) > MaxUsername {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func (r Request) validate() error {
	switch {
	case len(r.Body) > MaxBody:
		return ErrTooLarge
	case r.V != Version, !ValidAddress(r.From), !ValidAddress(r.To), !ValidOp(r.Op),
		len(r.Nonce) != NonceSize, r.At <= 0, !validUsername(r.Username):
		return ErrMalformed
	}
	return nil
}

func (p Reply) validate() error {
	switch {
	case len(p.Body) > MaxBody:
		return ErrTooLarge
	case p.V != Version, len(p.Nonce) != NonceSize, p.At <= 0,
		len(p.Code) > MaxCode, !validUsername(p.Username):
		return ErrMalformed
	}
	return nil
}

func withinSkew(atMillis int64, now time.Time) bool {
	d := time.Duration(now.UnixMilli()-atMillis) * time.Millisecond
	return d >= -MaxSkew && d <= MaxSkew
}

// Encode is the wire form.
func (r Request) Encode() ([]byte, error) { return encode(r, r.validate) }

// Encode is the wire form.
func (p Reply) Encode() ([]byte, error) { return encode(p, p.validate) }

func encode(v any, validate func() error) ([]byte, error) {
	if err := validate(); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// DecodeRequest reads a request: one JSON object of known fields, nothing
// after it, at most MaxWire bytes. It checks shape only; Verify checks trust.
func DecodeRequest(data []byte) (Request, error) {
	var r Request
	if err := decodeStrict(data, &r); err != nil {
		return Request{}, err
	}
	return r, r.validate()
}

// DecodeReply is DecodeRequest for a reply.
func DecodeReply(data []byte) (Reply, error) {
	var p Reply
	if err := decodeStrict(data, &p); err != nil {
		return Reply{}, err
	}
	return p, p.validate()
}

func decodeStrict(data []byte, v any) error {
	if len(data) > MaxWire {
		return ErrTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: data after the message", ErrMalformed)
	}
	return nil
}
