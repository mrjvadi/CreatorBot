package memberlinktest

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/membership"
)

// Quiet is a logger that says nothing.
func Quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Member is a fake ممبر bot: it answers member.check and member.channels from
// what the test told it, over the real bus and with real signatures.
type Member struct {
	Self  link.Self
	Store *MemStore

	mu       sync.Mutex
	answers  map[[2]int64]linkv1.CheckResult
	channels []linkv1.Channel
	asked    atomic.Int32
	stop     context.CancelFunc
	done     sync.WaitGroup
}

// World is a ممبر already paired with one consumer bot, the way the owner's
// browser would have done it.
type World struct {
	Member *Member
	// Consumer is the asking bot's pairing store; Self its identity.
	Consumer     *MemStore
	ConsumerSelf link.Self
	// Conn is the consumer's own connection to the bus.
	Conn *nats.Conn
	// Client asks the ممبر with a short timeout, so a dead one costs little.
	Client *link.Client
}

// NewWorld starts the ممبر on url and pairs it with a consumer of the given
// product. Stop the ممبر with World.Member.Stop to simulate it going away.
func NewWorld(t *testing.T, url, consumerProduct string) *World {
	t.Helper()
	ctx := t.Context()
	m := &Member{Store: NewMemStore(), answers: map[[2]int64]linkv1.CheckResult{}}
	m.Self = link.Self{Address: link.AddressOf("member-instance"), Product: "member", Username: func() string { return "member_bot" }}
	consSelf := link.Self{Address: link.AddressOf("consumer-instance"), Product: consumerProduct, Username: func() string { return "consumer_bot" }}
	cons := NewMemStore()
	_, in, err := m.Store.Create(ctx, link.NewPair{Address: consSelf.Address, Product: consumerProduct, Username: "consumer_bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cons.Put(ctx, link.NewPair{Address: m.Self.Address, Product: "member", Username: "member_bot"}, in); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.Confirm(ctx, consSelf.Address); err != nil {
		t.Fatal(err)
	}
	m.start(t, Connect(t, url))
	conn := Connect(t, url)
	return &World{Member: m, Consumer: cons, ConsumerSelf: consSelf, Conn: conn,
		Client: link.NewClient(conn, consSelf, cons, Quiet(), link.WithCallTimeout(300*time.Millisecond))}
}

func (m *Member) start(t *testing.T, conn *nats.Conn) {
	srv := link.NewServer(conn, m.Self, m.Store, Quiet())
	srv.Handle(linkv1.OpMemberCheck, m.check)
	srv.Handle(linkv1.OpMemberChannels, m.list)
	ctx, cancel := context.WithCancel(t.Context())
	m.stop = cancel
	m.done.Add(1)
	go func() {
		defer m.done.Done()
		if err := srv.Start(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(m.Stop)
	for deadline := time.Now().Add(5 * time.Second); conn.NumSubscriptions() == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	_ = conn.Flush()
}

// Stop makes the ممبر stop answering; later questions time out.
func (m *Member) Stop() { m.stop(); m.done.Wait() }

// Asked is how many member.check questions have arrived.
func (m *Member) Asked() int { return int(m.asked.Load()) }

// Answer sets what the ممبر says about user in chat. Without a call the
// answer is "unknown".
func (m *Member) Answer(chat, user int64, state linkv1.State, pass bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answers[[2]int64{chat, user}] = linkv1.CheckResult{State: state, Pass: pass, CheckedAt: time.Now().UnixMilli()}
}

// SetChannels sets the chats the ممبر says it covers.
func (m *Member) SetChannels(chs ...linkv1.Channel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.channels = chs
}

func (m *Member) check(_ context.Context, _ link.Pair, body []byte) (any, error) {
	var b linkv1.CheckBody
	if err := linkv1.DecodeBody(body, &b); err != nil {
		return nil, link.Errorf("bad_request", "%v", err)
	}
	m.asked.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.answers[[2]int64{b.ChatID, b.UserID}]; ok {
		return r, nil
	}
	return linkv1.CheckResult{State: linkv1.StateUnknown}, nil
}

func (m *Member) list(context.Context, link.Pair, []byte) (any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return linkv1.ChannelsResult{Channels: m.channels}, nil
}

var _ membership.Caller = (*link.Client)(nil)
