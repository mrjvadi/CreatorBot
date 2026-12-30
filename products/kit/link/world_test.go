package link

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

// bot is one customer bot in a test: its own tenant in the shared database,
// its own connection to the real broker.
type bot struct {
	self  Self
	store *PGStore
	conn  *nats.Conn
	name  atomic.Pointer[string]
}

func (b *bot) setName(n string) { b.name.Store(&n) }

// world is a provider (the ممبر) and a consumer, already paired.
type world struct {
	prov, cons *bot
	server     *Server
	client     *Client
	issued     Issued
	url        string
}

func newBot(t *testing.T, instance, product, name, url string, store *PGStore) *bot {
	t.Helper()
	b := &bot{store: store, conn: natsConn(t, url)}
	b.setName(name)
	b.self = Self{Address: AddressOf(instance), Product: product, Username: func() string { return *b.name.Load() }}
	return b
}

func newWorld(t *testing.T, serverOpts, clientOpts []Option) *world {
	t.Helper()
	db := newDB(t)
	url := natsURL(t)
	box := testBox(t, "c")
	w := &world{url: url}
	w.prov = newBot(t, "prov", "member", "member_bot", url, NewPGStore(tenantPool(t, db, "prov"), box))
	w.cons = newBot(t, "cons", "uploader", "uploader_bot", url, NewPGStore(tenantPool(t, db, "cons"), box))
	ctx := t.Context()
	_, in, err := w.prov.store.Create(ctx, NewPair{Address: w.cons.self.Address, Product: "uploader", Username: "uploader_old", Label: "u"})
	if err != nil {
		t.Fatal(err)
	}
	w.issued = in
	if _, err := w.cons.store.Put(ctx, NewPair{Address: w.prov.self.Address, Product: "member", Username: "member_old", Label: "m"}, in); err != nil {
		t.Fatal(err)
	}
	if _, err := w.prov.store.Confirm(ctx, w.cons.self.Address); err != nil {
		t.Fatal(err)
	}
	w.server = NewServer(w.prov.conn, w.prov.self, w.prov.store, quiet(), serverOpts...)
	w.client = NewClient(w.cons.conn, w.cons.self, w.cons.store, quiet(), clientOpts...)
	return w
}

// start runs the server until the test ends and waits for it to stop.
func (w *world) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := w.server.Start(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); wg.Wait() })
	if err := w.prov.conn.Flush(); err != nil {
		t.Fatal(err)
	}
	waitSubscribed(t, w.prov.conn)
}

func waitSubscribed(t *testing.T, c *nats.Conn) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if c.NumSubscriptions() > 0 {
			_ = c.Flush()
			return
		}
	}
	t.Fatal("the server did not subscribe")
}

// handleEcho makes the provider answer member.check with the chat id it got.
func (w *world) handleEcho(calls *atomic.Int32) {
	w.server.Handle(linkv1.OpMemberCheck, func(_ context.Context, _ Pair, body []byte) (any, error) {
		calls.Add(1)
		var in linkv1.CheckBody
		if err := linkv1.DecodeBody(body, &in); err != nil {
			return nil, Errorf("bad_body", "%v", err)
		}
		return linkv1.CheckResult{State: linkv1.StateMember, Pass: true, CheckedAt: in.ChatID}, nil
	})
}

func (w *world) ask(ctx context.Context, chat int64) (linkv1.CheckResult, error) {
	var out linkv1.CheckResult
	err := w.client.Call(ctx, w.prov.self.Address, linkv1.OpMemberCheck, linkv1.CheckBody{ChatID: chat, UserID: 5}, &out)
	return out, err
}

// raw sends a hand-made request and reports whether anything answered.
func (w *world) raw(t *testing.T, req linkv1.Request) bool {
	t.Helper()
	data, err := req.Encode()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	_, err = w.cons.conn.RequestWithContext(ctx, req.Subject(), data)
	return err == nil
}

func (w *world) signed(t *testing.T, from string, keyID uint16, key linkv1.Key, at time.Time) linkv1.Request {
	t.Helper()
	nonce, _ := linkv1.NewNonce()
	body, _ := linkv1.EncodeBody(linkv1.CheckBody{ChatID: -9, UserID: 5})
	r, err := linkv1.NewRequest(from, w.prov.self.Address, keyID, linkv1.OpMemberCheck, "x", body, nonce, at).Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
