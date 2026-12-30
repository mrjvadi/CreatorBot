package baseprog

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/micro"
)

// Requester is the one thing the gateway needs from the baseProg NATS
// connection; *nats.Conn satisfies it.
type Requester interface {
	RequestWithContext(ctx context.Context, subj string, data []byte) (*nats.Msg, error)
}

// Limits of one upstream call.
const (
	CallTimeout   = 5 * time.Second
	MaxReplyBytes = 1 << 20
)

// CallError is a failed call, already mapped to what a customer may be told.
// Status is the HTTP status the public API answers with.
type CallError struct {
	Status  int
	Message string
	// Detail is the upstream's own words. It may carry internals: it is for
	// the panel to recognise a cause, never to show.
	Detail string
}

func (e *CallError) Error() string { return e.Message }

// Gateway is the only door from the panel to the baseProg bus. That bus is
// shared with unrelated systems, so nothing but a subject built by Subject
// from validated parts is ever requested, and only for an endpoint the caller
// is allowed to name: the documented catalogue (customers), or an endpoint of
// a discovered service that announced platform=baseProg (operator keys).
type Gateway struct {
	req      Requester
	discover func(context.Context) ([]Service, error)

	mu       sync.Mutex
	known    map[string]bool
	knownAt  time.Time
	knownTTL time.Duration
	now      func() time.Time
}

// NewGateway wires the gateway. discover may be nil: operator keys are then
// refused, customers are unaffected.
func NewGateway(req Requester, discover func(context.Context) ([]Service, error)) *Gateway {
	return &Gateway{req: req, discover: discover, knownTTL: 30 * time.Second, now: time.Now}
}

// Available reports whether a bus connection exists.
func (g *Gateway) Available() bool { return g != nil && g.req != nil }

// Documented calls an endpoint of the catalogue with an already built request.
func (g *Gateway) Documented(ctx context.Context, service, endpoint string, payload []byte) ([]byte, error) {
	if _, ok := Find(service, endpoint); !ok {
		return nil, &CallError{Status: 404, Message: "چنین endpointی وجود ندارد"}
	}
	return g.call(ctx, service, endpoint, payload)
}

// Discovered calls any endpoint of a discovered baseProg service, except
// those whose name says they change something. It is for operator keys only.
func (g *Gateway) Discovered(ctx context.Context, service, endpoint string, payload []byte) ([]byte, error) {
	if !ValidName(service) || !ValidName(endpoint) || writeLike(endpoint) {
		return nil, &CallError{Status: 404, Message: "endpoint مجاز نیست"}
	}
	subj, _ := Subject(service, endpoint)
	ok, err := g.isDiscovered(ctx, subj)
	if err != nil {
		return nil, &CallError{Status: 503, Message: "سرویس‌ها در دسترس نیستند"}
	}
	if !ok {
		return nil, &CallError{Status: 404, Message: "این endpoint در میان سرویس‌های فعال نیست"}
	}
	return g.call(ctx, service, endpoint, payload)
}

var writeWords = []string{"create", "update", "delete", "remove", "invalidate", "admin", "set", "clear", "reset", "purge", "write", "put", "drop", "revoke", "grant"}

// writeLike refuses endpoint names that sound like changes. An operator key
// reads a value; it must never be a way to trigger an action.
func writeLike(name string) bool {
	for _, part := range strings.Split(name, "-") {
		if slices.Contains(writeWords, part) {
			return true
		}
	}
	return false
}

func (g *Gateway) isDiscovered(ctx context.Context, subject string) (bool, error) {
	if g.discover == nil {
		return false, errors.New("no discovery")
	}
	g.mu.Lock()
	if g.known != nil && g.now().Sub(g.knownAt) < g.knownTTL {
		ok := g.known[subject]
		g.mu.Unlock()
		return ok, nil
	}
	g.mu.Unlock()
	items, err := g.discover(ctx)
	if err != nil {
		return false, err
	}
	set := map[string]bool{}
	for _, s := range items {
		for _, e := range s.Endpoints {
			set[e] = true
		}
	}
	g.mu.Lock()
	g.known, g.knownAt = set, g.now()
	g.mu.Unlock()
	return set[subject], nil
}

func (g *Gateway) call(ctx context.Context, service, endpoint string, payload []byte) ([]byte, error) {
	if !g.Available() {
		return nil, &CallError{Status: 503, Message: "سرویس‌ها در دسترس نیستند"}
	}
	subject, err := Subject(service, endpoint)
	if err != nil {
		return nil, &CallError{Status: 404, Message: "چنین endpointی وجود ندارد"}
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	msg, err := g.req.RequestWithContext(ctx, subject, payload)
	switch {
	case errors.Is(err, nats.ErrNoResponders):
		return nil, &CallError{Status: 503, Message: "این سرویس فعلاً در دسترس نیست"}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, nats.ErrTimeout):
		return nil, &CallError{Status: 502, Message: "سرویس در مهلت مقرر پاسخ نداد"}
	case err != nil:
		return nil, &CallError{Status: 502, Message: "ارتباط با سرویس برقرار نشد"}
	}
	if code := msg.Header.Get(micro.ErrorCodeHeader); code != "" {
		text := CleanText(msg.Header.Get(micro.ErrorHeader), 300)
		switch code {
		case "400":
			return nil, &CallError{Status: 400, Message: stripPrefix(text)}
		case "404":
			return nil, &CallError{Status: 404, Message: stripPrefix(text)}
		}
		// 5xx text is the upstream's own and may carry internals.
		return nil, &CallError{Status: 502, Message: "سرویس پشتیبان نتوانست درخواست را انجام دهد", Detail: text}
	}
	if len(msg.Data) > MaxReplyBytes {
		return nil, &CallError{Status: 502, Message: "پاسخ سرویس بیش از حد بزرگ است"}
	}
	if !utf8.Valid(msg.Data) {
		return nil, &CallError{Status: 502, Message: "پاسخ سرویس معتبر نیست"}
	}
	return msg.Data, nil
}

// stripPrefix drops baseProg's "bad request: " / "not found: " lead-in, which
// is a Go sentinel's text, not something to show.
func stripPrefix(s string) string {
	for _, p := range []string{"bad request: ", "not found: "} {
		s = strings.TrimPrefix(s, p)
	}
	if s == "" {
		return "درخواست پذیرفته نشد"
	}
	return s
}
