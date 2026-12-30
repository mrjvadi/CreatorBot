package linkv1

import (
	"crypto/hmac"
	"time"
)

// Sign returns the request with its MAC set.
func (r Request) Sign(key Key) (Request, error) {
	if err := r.validate(); err != nil {
		return Request{}, err
	}
	r.MAC = requestMAC(key, r)
	return r, nil
}

// Verify decides whether to answer. subject is the subject the message
// arrived on, self is this bot's own address and key is the pairing key named
// by r.KeyID (the caller looks it up; no key for the id means no answer).
//
// Every check runs, the MAC included, before any result is chosen, so how long
// a refusal takes does not tell which check failed. The error is for the
// verifier's own log: on any error the verifier sends nothing back.
func (r Request) Verify(subject, self string, key Key, now time.Time) error {
	if err := r.validate(); err != nil {
		return err
	}
	macOK := hmac.Equal(r.MAC, requestMAC(key, r))
	onTarget := r.To == self && subject == r.Subject()
	switch {
	case !onTarget:
		return ErrWrongTarget
	case !macOK:
		return ErrBadMAC
	case !withinSkew(r.At, now):
		return ErrSkew
	}
	return nil
}

// Sign returns the reply with its MAC set. req is the request being answered.
func (p Reply) Sign(key Key, req Request) (Reply, error) {
	if err := p.validate(); err != nil {
		return Reply{}, err
	}
	if !hmac.Equal(p.Nonce, req.Nonce) {
		return Reply{}, ErrNonceMismatch
	}
	p.MAC = replyMAC(key, req, p)
	return p, nil
}

// Verify decides whether to believe an answer to req. A reply that fails is
// treated as no answer at all (the client falls back to its own check).
func (p Reply) Verify(req Request, key Key, now time.Time) error {
	if err := p.validate(); err != nil {
		return err
	}
	macOK := hmac.Equal(p.MAC, replyMAC(key, req, p))
	sameReq := hmac.Equal(p.Nonce, req.Nonce)
	switch {
	case !sameReq:
		return ErrNonceMismatch
	case !macOK:
		return ErrBadMAC
	case !withinSkew(p.At, now):
		return ErrSkew
	}
	return nil
}
