package link

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// Handler answers one op from a verified, paired peer. body is the request's
// body, exactly as sent. A returned CodedError refuses with its code; resp is
// encoded as the reply's body (nil answers an empty object).
type Handler func(ctx context.Context, peer Pair, body []byte) (resp any, err error)

// Server answers paired peers. A message that does not verify (unknown
// sender, wrong key, bad MAC, stale or malformed) gets no reply at all, so a
// stranger cannot even tell whether this bot exists.
type Server struct {
	bus      Bus
	self     Self
	store    Store
	log      *slog.Logger
	cfg      settings
	limiter  *limiter
	mu       sync.RWMutex
	handlers map[string]Handler
}

// NewServer builds a Server. Register handlers with Handle before Start.
func NewServer(conn Bus, self Self, store Store, log *slog.Logger, opts ...Option) *Server {
	cfg := build(opts)
	return &Server{bus: conn, self: self, store: store, log: log, cfg: cfg,
		limiter: newLimiter(cfg.rate, cfg.burst, cfg.now), handlers: map[string]Handler{}}
}

// Handle registers the handler of op.
func (s *Server) Handle(op string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[op] = h
}

// Start listens until ctx ends, then stops taking messages and waits for the
// ones in flight. It returns an error only when it cannot subscribe.
func (s *Server) Start(ctx context.Context) error {
	var wg sync.WaitGroup
	slots := make(chan struct{}, s.cfg.maxInFlight)
	subject := linkv1.SubjPrefix + "." + s.self.Address + ".*"
	sub, err := s.bus.QueueSubscribe(subject, linkv1.SubjQueue, func(msg *nats.Msg) {
		select {
		case slots <- struct{}{}:
		default:
			return // overloaded: silence is the answer, the asker times out
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			s.serve(ctx, msg)
		}()
	})
	if err != nil {
		return fmt.Errorf("link: subscribing to %s: %w", subject, err)
	}
	<-ctx.Done()
	if err := sub.Unsubscribe(); err != nil && !errors.Is(err, nats.ErrConnectionClosed) {
		s.log.Warn("link: unsubscribe", "err", err)
	}
	wg.Wait()
	return nil
}

// serve verifies one message and answers it. Every refusal to answer is
// silent; the debug line names only the reason, never a key or a body.
func (s *Server) serve(ctx context.Context, msg *nats.Msg) {
	req, key, peer, ok := s.verify(ctx, msg)
	if !ok {
		return
	}
	code, body := "rate_limited", []byte(nil)
	if s.limiter.allow(peer.Address) {
		s.touch(ctx, peer.Address, req.Username, s.cfg.now(), "")
		code, body = s.run(ctx, peer, req)
	}
	rep := linkv1.NewReply(req, code == "", code, s.self.username(), body, s.cfg.now())
	signed, err := rep.Sign(key, req)
	if err != nil {
		s.log.Warn("link: signing a reply", "op", req.Op, "err", err)
		return
	}
	data, err := signed.Encode()
	if err != nil {
		s.log.Warn("link: encoding a reply", "op", req.Op, "err", err)
		return
	}
	if err := msg.Respond(data); err != nil {
		s.log.Debug("link: replying", "err", err)
	}
}

func (s *Server) verify(ctx context.Context, msg *nats.Msg) (linkv1.Request, linkv1.Key, Pair, bool) {
	req, err := linkv1.DecodeRequest(msg.Data)
	if err != nil {
		s.log.Debug("link: dropped", "reason", "malformed")
		return linkv1.Request{}, linkv1.Key{}, Pair{}, false
	}
	peer, key, err := s.store.Key(ctx, req.From, req.KeyID)
	if err != nil {
		s.log.Debug("link: dropped", "reason", "unknown sender or key")
		return linkv1.Request{}, linkv1.Key{}, Pair{}, false
	}
	if err := req.Verify(msg.Subject, s.self.Address, key, s.cfg.now()); err != nil {
		s.log.Debug("link: dropped", "reason", "not verified", "err", err)
		return linkv1.Request{}, linkv1.Key{}, Pair{}, false
	}
	return req, key, peer, true
}

// run calls the op's handler under a deadline and turns its outcome into a
// reply code and body. The code is empty when it worked.
func (s *Server) run(ctx context.Context, peer Pair, req linkv1.Request) (string, []byte) {
	s.mu.RLock()
	h := s.handlers[req.Op]
	s.mu.RUnlock()
	if h == nil {
		return "unknown_op", nil
	}
	hctx, cancel := context.WithTimeout(ctx, s.cfg.handlerTime)
	defer cancel()
	out, err := h(hctx, peer, req.Body)
	if err != nil {
		var coded *CodedError
		if errors.As(err, &coded) {
			return coded.Code, nil
		}
		s.log.Warn("link: handler failed", "op", req.Op, "err", err)
		return "internal", nil
	}
	if out == nil {
		out = struct{}{}
	}
	body, err := linkv1.EncodeBody(out)
	if err != nil {
		s.log.Warn("link: encoding a handler's answer", "op", req.Op, "err", err)
		return "internal", nil
	}
	return "", body
}

// touch records the exchange without ever holding up or failing the answer.
func (s *Server) touch(ctx context.Context, address, username string, at time.Time, errText string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.store.Touch(ctx, address, username, at, errText); err != nil {
		s.log.Warn("link: recording an exchange", "err", err)
	}
}
