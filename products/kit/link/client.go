package link

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// Client asks paired peers.
type Client struct {
	bus   Bus
	self  Self
	store Store
	log   *slog.Logger
	cfg   settings
}

// NewClient builds a Client.
func NewClient(conn Bus, self Self, store Store, log *slog.Logger, opts ...Option) *Client {
	return &Client{bus: conn, self: self, store: store, log: log, cfg: build(opts)}
}

// Call sends op to the paired bot at peerAddress and decodes its answer into
// resp (nil to ignore it). It waits at most the call timeout (1.5 s by
// default) or until ctx ends, whichever is first. A reply that does not verify
// is treated as no answer. It returns ErrNotPaired, ErrNoAnswer or
// ErrRefused; a verified reply refreshes the peer's stored @username.
func (c *Client) Call(ctx context.Context, peerAddress, op string, req, resp any) error {
	peer, key, err := c.store.Signing(ctx, peerAddress)
	if err != nil {
		if isNotFound(err) {
			return ErrNotPaired
		}
		return fmt.Errorf("link: reading the pairing: %w", err)
	}
	wire, signed, err := c.build(peer, key, op, req)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, c.cfg.callTimeout)
	defer cancel()
	msg, err := c.bus.RequestWithContext(cctx, signed.Subject(), wire)
	if err != nil {
		c.touch(ctx, peerAddress, "", time.Time{}, "no_answer")
		return fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	return c.finish(ctx, peerAddress, key, signed, msg.Data, resp)
}

func (c *Client) build(peer Pair, key linkv1.Key, op string, req any) ([]byte, linkv1.Request, error) {
	if req == nil {
		req = struct{}{}
	}
	body, err := linkv1.EncodeBody(req)
	if err != nil {
		return nil, linkv1.Request{}, fmt.Errorf("link: encoding the request: %w", err)
	}
	nonce, err := linkv1.NewNonce()
	if err != nil {
		return nil, linkv1.Request{}, err
	}
	r := linkv1.NewRequest(c.self.Address, peer.Address, peer.KeyID, op, c.self.username(), body, nonce, c.cfg.now())
	signed, err := r.Sign(key)
	if err != nil {
		return nil, linkv1.Request{}, fmt.Errorf("link: signing the request: %w", err)
	}
	wire, err := signed.Encode()
	return wire, signed, err
}

func (c *Client) finish(ctx context.Context, peerAddress string, key linkv1.Key, req linkv1.Request, data []byte, resp any) error {
	rep, err := linkv1.DecodeReply(data)
	if err == nil {
		err = rep.Verify(req, key, c.cfg.now())
	}
	if err != nil {
		c.touch(ctx, peerAddress, "", time.Time{}, "bad_reply")
		return fmt.Errorf("%w: the reply was not verified: %w", ErrNoAnswer, err)
	}
	if !rep.OK {
		c.touch(ctx, peerAddress, rep.Username, c.cfg.now(), rep.Code)
		return ErrRefused{Code: rep.Code}
	}
	c.touch(ctx, peerAddress, rep.Username, c.cfg.now(), "")
	if resp == nil {
		return nil
	}
	if err := linkv1.DecodeBody(rep.Body, resp); err != nil {
		return fmt.Errorf("link: reading the answer: %w", err)
	}
	return nil
}

// touch records the exchange; it must work even when the call's own context
// has ended, and never fails the call.
func (c *Client) touch(ctx context.Context, address, username string, at time.Time, errText string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := c.store.Touch(ctx, address, username, at, errText); err != nil {
		c.log.Warn("link: recording an exchange", "err", err)
	}
}
