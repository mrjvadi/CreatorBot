package natsroles_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	natsroles "github.com/mrjvadi/platform-nats"
)

// These tests are the proof of DESIGN §6: the generated configuration is run
// by a real nats-server and each claim about what a role can and cannot do is
// tried against it. They skip when nats-server is not on PATH.

type bus struct {
	url string
	dir string
	log string
}

func startBus(t *testing.T) *bus {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not on PATH")
	}
	dir := t.TempDir()
	if _, err := natsroles.Generate(dir, []string{"s1", "s2"}, true); err != nil {
		t.Fatal(err)
	}

	port, mon := freePort(t), freePort(t)
	logPath := filepath.Join(dir, "server.log")
	// The generated nats.conf is used as it is; only the ports are overridden
	// so that tests do not collide with each other or with a real server.
	cmd := exec.Command(bin, "-c", filepath.Join(dir, "nats.conf"),
		"-a", "127.0.0.1", "-p", fmt.Sprint(port), "-m", fmt.Sprint(mon), "-l", logPath)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			_ = c.Close()
			return &bus{url: "nats://" + addr, dir: dir, log: logPath}
		}
	}
	t.Fatal("nats-server did not come up")
	return nil
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// useRole loads a role's env file into the process environment, exactly as a
// service would receive it, and clears whatever the previous role left.
func (b *bus) useRole(t *testing.T, role string) {
	t.Helper()
	t.Setenv(natsx.EnvNKeySeed, "")
	t.Setenv(natsx.EnvNKeySeedFile, "")
	t.Setenv(natsx.EnvInboxPrefix, "")
	raw, err := os.ReadFile(filepath.Join(b.dir, "env", role+".env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		k, v, _ := strings.Cut(line, "=")
		t.Setenv(k, v)
	}
}

// errs collects the asynchronous errors a connection reports.
type errs struct {
	mu   sync.Mutex
	list []string
}

func (e *errs) handler() nats.ErrHandler {
	return func(_ *nats.Conn, _ *nats.Subscription, err error) {
		e.mu.Lock()
		e.list = append(e.list, err.Error())
		e.mu.Unlock()
	}
}

// violation waits for a permissions violation mentioning subject.
func (e *errs) violation(subject string) bool {
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.mu.Lock()
		for _, m := range e.list {
			if strings.Contains(m, "Permissions Violation") && strings.Contains(m, subject) {
				e.mu.Unlock()
				return true
			}
		}
		e.mu.Unlock()
	}
	return false
}

func (e *errs) reset() {
	e.mu.Lock()
	e.list = nil
	e.mu.Unlock()
}

func (e *errs) none() bool {
	time.Sleep(300 * time.Millisecond)
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.list) == 0
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// raw dials as a role with the nats.go client directly.
func (b *bus) raw(t *testing.T, role string) (*nats.Conn, *errs) {
	t.Helper()
	b.useRole(t, role)
	opts, err := natsx.AuthFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	e := &errs{}
	opts = append(opts, nats.ErrorHandler(e.handler()))
	nc, err := nats.Connect(b.url, opts...)
	if err != nil {
		t.Fatalf("%s: connect: %v", role, err)
	}
	t.Cleanup(nc.Close)
	return nc, e
}

// svc dials as a role through natsx, the way a service does.
func (b *bus) svc(t *testing.T, role string) (*natsx.Conn, *errs) {
	t.Helper()
	b.useRole(t, role)
	e := &errs{}
	c, err := natsx.Connect(b.url, role, quiet(), natsx.WithEnvAuth(),
		natsx.WithNATSOptions(nats.ErrorHandler(e.handler())),
		natsx.WithTimeout(time.Second))
	if err != nil {
		t.Fatalf("%s: connect: %v", role, err)
	}
	t.Cleanup(c.Close)
	return c, e
}

type pingReq struct {
	N int `json:"n"`
}
type pingRes struct {
	Pong int `json:"pong"`
}

// answer serves subject and counts the requests it actually received.
func answer(t *testing.T, c *natsx.Conn, subject, queue string) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	err := c.QueueRespond(subject, queue, func(_ context.Context, body []byte) (any, error) {
		n.Add(1)
		r, _ := natsx.Decode[pingReq](body)
		return errorsv1.Ok(pingRes{Pong: r.N}), nil
	})
	if err != nil {
		t.Fatalf("serve %s: %v", subject, err)
	}
	return &n
}

func ask(c *natsx.Conn, subject string) (pingRes, error) {
	return natsx.Request[pingReq, pingRes](context.Background(), c, subject, pingReq{N: 7})
}

// 1: a requester with a custom inbox prefix gets its answer through
// RequestWithContext, and the answer comes back on _INBOX.creator.*.
func TestACreatorRequestIsAnsweredOnItsOwnInbox(t *testing.T) {
	b := startBus(t)

	walletNC, _ := b.raw(t, "wallet")
	replies := make(chan string, 1)
	if _, err := walletNC.QueueSubscribe(walletv1.SubjBalance, walletv1.SubjQueue, func(m *nats.Msg) {
		replies <- m.Reply
		body, _ := json.Marshal(errorsv1.Ok(pingRes{Pong: 7}))
		_ = m.Respond(body)
	}); err != nil {
		t.Fatal(err)
	}
	_ = walletNC.Flush()

	creator, e := b.svc(t, "creator")
	res, err := ask(creator, walletv1.SubjBalance)
	if err != nil || res.Pong != 7 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if reply := <-replies; !strings.HasPrefix(reply, "_INBOX.creator.") {
		t.Fatalf("reply subject %q is not under _INBOX.creator.", reply)
	}
	if !e.none() {
		t.Fatalf("unexpected async errors: %v", e.list)
	}
}

// 2: the product asks the member bot whether someone is a member.
func TestAProductCanAskTheMemberBot(t *testing.T) {
	b := startBus(t)
	bot, _ := b.svc(t, "memberbot")
	served := answer(t, bot, memberv1.SubjCheck, memberv1.SubjQueue)

	product, e := b.svc(t, "product")
	if res, err := ask(product, memberv1.SubjCheck); err != nil || res.Pong != 7 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if served.Load() != 1 || !e.none() {
		t.Fatalf("served=%d errs=%v", served.Load(), e.list)
	}
}

// 3: the product may not call the wallet; the request never reaches it.
func TestAProductCannotCallTheWallet(t *testing.T) {
	b := startBus(t)
	w, _ := b.svc(t, "wallet")
	served := answer(t, w, walletv1.SubjBalance, walletv1.SubjQueue)

	product, e := b.svc(t, "product")
	_, err := ask(product, walletv1.SubjBalance)
	if err == nil {
		t.Fatal("product reached the wallet")
	}
	var ev *errorsv1.Error
	if errors.As(err, &ev) {
		t.Logf("refusal surfaced as code %v", ev.Code)
	}
	if served.Load() != 0 {
		t.Fatal("the wallet received the product's request")
	}
	if !e.violation(walletv1.SubjBalance) {
		t.Fatalf("client saw no permission violation: %v", e.list)
	}
	logged, _ := os.ReadFile(b.log)
	if !strings.Contains(string(logged), "Publish Violation") || !strings.Contains(string(logged), "Subject \""+walletv1.SubjBalance+"\"") {
		t.Fatalf("server log has no violation:\n%s", logged)
	}
}

// 4: the product cannot pose as the member bot, queue group or not.
func TestAProductCannotAnswerMemberChecks(t *testing.T) {
	b := startBus(t)
	nc, e := b.raw(t, "product")

	if _, err := nc.QueueSubscribe(memberv1.SubjCheck, memberv1.SubjQueue, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(memberv1.SubjCheck) {
		t.Fatalf("queue subscribe was accepted: %v", e.list)
	}

	e.reset()
	if _, err := nc.Subscribe(memberv1.SubjCheck, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(memberv1.SubjCheck) {
		t.Fatal("plain subscribe was accepted")
	}

	// And behaviourally: a real member check goes only to the real bot.
	bot, _ := b.svc(t, "memberbot")
	served := answer(t, bot, memberv1.SubjCheck, memberv1.SubjQueue)
	ads, _ := b.svc(t, "ads")
	if _, err := ask(ads, memberv1.SubjCheck); err != nil {
		t.Fatal(err)
	}
	if served.Load() != 1 {
		t.Fatalf("member bot served %d", served.Load())
	}
}

// 5: the product cannot read the creator's replies.
func TestAProductCannotReadTheCreatorsInbox(t *testing.T) {
	b := startBus(t)
	prodNC, e := b.raw(t, "product")
	stolen := make(chan *nats.Msg, 4)
	if _, err := prodNC.Subscribe("_INBOX.creator.>", func(m *nats.Msg) { stolen <- m }); err != nil {
		t.Fatal(err)
	}
	_ = prodNC.Flush()
	if !e.violation("_INBOX.creator.>") {
		t.Fatalf("subscribe to the creator's inbox was accepted: %v", e.list)
	}

	// Behavioural: a real exchange of the creator is not seen by the product.
	w, _ := b.svc(t, "wallet")
	answer(t, w, walletv1.SubjBalance, walletv1.SubjQueue)
	creator, _ := b.svc(t, "creator")
	if _, err := ask(creator, walletv1.SubjBalance); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-stolen:
		t.Fatalf("product saw %q", m.Subject)
	case <-time.After(300 * time.Millisecond):
	}
}

// 6: an agent serves its own server and only its own.
func TestAnAgentServesOnlyItsOwnServer(t *testing.T) {
	b := startBus(t)
	agent, _ := b.svc(t, "agent-s1")
	served := answer(t, agent, agentv1.Subject("s1", agentv1.CmdStatus), agentv1.SubjQueue)

	creator, _ := b.svc(t, "creator")
	if res, err := ask(creator, agentv1.Subject("s1", agentv1.CmdStatus)); err != nil || res.Pong != 7 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if served.Load() != 1 {
		t.Fatalf("served=%d", served.Load())
	}

	nc, e := b.raw(t, "agent-s1")
	other := agentv1.Subject("s2", agentv1.CmdStatus)
	if _, err := nc.QueueSubscribe(other, agentv1.SubjQueue, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(other) {
		t.Fatalf("agent-s1 subscribed to %s: %v", other, e.list)
	}
	// Behavioural: a command for s2 never reaches agent-s1.
	if _, err := ask(creator, other); err == nil {
		t.Fatal("a command for s2 was answered")
	}
	if served.Load() != 1 {
		t.Fatal("agent-s1 received s2's command")
	}
}

// 7: no key and a wrong key are both refused at connect.
func TestAConnectionWithoutAValidKeyIsRefused(t *testing.T) {
	b := startBus(t)

	t.Setenv(natsx.EnvNKeySeed, "")
	t.Setenv(natsx.EnvNKeySeedFile, "")
	t.Setenv(natsx.EnvInboxPrefix, "")
	if c, err := natsx.Connect(b.url, "anon", quiet(), natsx.WithEnvAuth()); err == nil {
		c.Close()
		t.Fatal("a connection with no key was accepted")
	}

	kp, _ := nkeys.CreateUser()
	seed, _ := kp.Seed()
	t.Setenv(natsx.EnvNKeySeed, string(seed))
	if c, err := natsx.Connect(b.url, "stranger", quiet(), natsx.WithEnvAuth()); err == nil {
		c.Close()
		t.Fatal("a key the server does not know was accepted")
	}
}

// 8: a responder must be in its queue group.
func TestAResponderCannotSubscribeWithoutItsQueueGroup(t *testing.T) {
	b := startBus(t)
	nc, e := b.raw(t, "memberbot")

	if _, err := nc.Subscribe(memberv1.SubjCheck, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(memberv1.SubjCheck) {
		t.Fatalf("plain subscribe was accepted: %v", e.list)
	}

	e.reset()
	if _, err := nc.QueueSubscribe(memberv1.SubjCheck, "some-other-group", func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.violation(memberv1.SubjCheck) {
		t.Fatal("a foreign queue group was accepted")
	}

	e.reset()
	if _, err := nc.QueueSubscribe(memberv1.SubjCheck, memberv1.SubjQueue, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !e.none() {
		t.Fatalf("the proper queue subscribe was refused: %v", e.list)
	}
}

// 9: only agents publish heartbeats; the creator consumes them in its queue.
func TestOnlyAgentsPublishHeartbeats(t *testing.T) {
	b := startBus(t)
	creatorNC, _ := b.raw(t, "creator")
	beats := make(chan *nats.Msg, 4)
	if _, err := creatorNC.QueueSubscribe(agentv1.SubjHeartbeat, "creator-workers", func(m *nats.Msg) { beats <- m }); err != nil {
		t.Fatal(err)
	}
	_ = creatorNC.Flush()

	prodNC, e := b.raw(t, "product")
	if err := prodNC.Publish(agentv1.SubjHeartbeat, []byte("forged")); err != nil {
		t.Fatal(err)
	}
	_ = prodNC.Flush()
	if !e.violation(agentv1.SubjHeartbeat) {
		t.Fatalf("product's heartbeat was accepted: %v", e.list)
	}
	select {
	case m := <-beats:
		t.Fatalf("creator received a forged heartbeat: %s", m.Data)
	case <-time.After(300 * time.Millisecond):
	}

	agentNC, ae := b.raw(t, "agent-s1")
	if err := agentNC.Publish(agentv1.SubjHeartbeat, []byte("real")); err != nil {
		t.Fatal(err)
	}
	_ = agentNC.Flush()
	select {
	case m := <-beats:
		if string(m.Data) != "real" {
			t.Fatalf("got %s", m.Data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("creator did not receive the agent's heartbeat")
	}
	if !ae.none() {
		t.Fatalf("agent errors: %v", ae.list)
	}
}

// Beyond the nine: the ads membership flow and the wallet's own answer path.
func TestAdsConsumesMembershipReportsAndAProductCanSendThem(t *testing.T) {
	b := startBus(t)
	adsNC, ae := b.raw(t, "ads")
	got := make(chan struct{}, 1)
	if _, err := adsNC.QueueSubscribe(sponsorv1.SubjMembership, sponsorv1.SubjQueue, func(*nats.Msg) { got <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	_ = adsNC.Flush()

	prod, pe := b.raw(t, "product")
	_ = prod.Publish(sponsorv1.SubjMembership, []byte("{}"))
	_ = prod.Flush()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("membership report did not arrive")
	}
	if !ae.none() || !pe.none() {
		t.Fatalf("ads=%v product=%v", ae.list, pe.list)
	}
}

// Every subscription a role is granted must actually be usable: a typo in the
// queue syntax or a wildcard the server reads differently would otherwise
// show up only when that service starts.
func TestEveryGrantedSubscriptionIsAcceptedByTheServer(t *testing.T) {
	b := startBus(t)
	for _, r := range allRoles(t) {
		nc, e := b.raw(t, r.Name)
		for _, entry := range r.Subscribe {
			f := strings.Fields(entry)
			var err error
			if len(f) == 2 {
				_, err = nc.QueueSubscribe(f[0], f[1], func(*nats.Msg) {})
			} else {
				_, err = nc.Subscribe(f[0], func(*nats.Msg) {})
			}
			if err != nil {
				t.Errorf("%s: %q: %v", r.Name, entry, err)
			}
		}
		_ = nc.Flush()
		if !e.none() {
			t.Errorf("%s: server refused a granted subscription: %v", r.Name, e.list)
		}
	}
}

// 12: the wallet bot reaches the wallet's user-facing subjects, and only those:
// the general money subjects and the operator subjects never reach the wallet.
func TestTheWalletBotReachesItsSubjectsAndNoOthers(t *testing.T) {
	b := startBus(t)
	w, _ := b.svc(t, "wallet")
	for _, s := range []string{walletv1.SubjP2P, walletv1.SubjStatement, walletv1.SubjWithdrawRequest, walletv1.SubjBalance} {
		answer(t, w, s, walletv1.SubjQueue)
	}
	refused := map[string]*atomic.Int64{}
	for _, s := range []string{walletv1.SubjTransfer, walletv1.SubjPay, walletv1.SubjHold, walletv1.SubjCapture,
		walletv1.SubjRelease, walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawClaim, walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawTotals} {
		refused[s] = answer(t, w, s, walletv1.SubjQueue)
	}

	for _, s := range []string{walletv1.SubjP2P, walletv1.SubjStatement, walletv1.SubjWithdrawRequest, walletv1.SubjBalance} {
		bot, e := b.svc(t, "walletbot")
		if res, err := ask(bot, s); err != nil || res.Pong != 7 {
			t.Errorf("walletbot -> %s: res=%+v err=%v", s, res, err)
		}
		if !e.none() {
			t.Errorf("walletbot -> %s: %v", s, e.list)
		}
	}
	for s, served := range refused {
		bot, e := b.svc(t, "walletbot")
		if _, err := ask(bot, s); err == nil {
			t.Errorf("walletbot reached %s", s)
		}
		if !e.violation(s) {
			t.Errorf("walletbot -> %s: no permission violation: %v", s, e.list)
		}
		if served.Load() != 0 {
			t.Errorf("the wallet received walletbot's request to %s", s)
		}
	}
}

// 13: the creator and ads bots cannot reach the wallet's P2P, withdrawal or
// operator subjects, and only the panel reaches the operator ones.
func TestOnlyThePanelReachesTheWithdrawalOperatorSubjects(t *testing.T) {
	b := startBus(t)
	w, _ := b.svc(t, "wallet")
	decide := answer(t, w, walletv1.SubjAdminWithdrawDecide, walletv1.SubjQueue)
	claim := answer(t, w, walletv1.SubjAdminWithdrawClaim, walletv1.SubjQueue)
	p2p := answer(t, w, walletv1.SubjP2P, walletv1.SubjQueue)

	panel, e := b.svc(t, "panel")
	if res, err := ask(panel, walletv1.SubjAdminWithdrawDecide); err != nil || res.Pong != 7 {
		t.Fatalf("panel: res=%+v err=%v", res, err)
	}
	if !e.none() {
		t.Fatalf("panel: %v", e.list)
	}
	if res, err := ask(panel, walletv1.SubjAdminWithdrawClaim); err != nil || res.Pong != 7 {
		t.Fatalf("panel claim: res=%+v err=%v", res, err)
	}
	for _, role := range []string{"walletbot", "creatorbot", "adsbot", "product", "ads", "edge"} {
		for _, subj := range []string{walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawClaim} {
			c, e := b.svc(t, role)
			if _, err := ask(c, subj); err == nil {
				t.Errorf("%s reached %s", role, subj)
			}
			if !e.violation(subj) {
				t.Errorf("%s: no violation for %s: %v", role, subj, e.list)
			}
		}
	}
	for _, role := range []string{"creatorbot", "adsbot"} {
		c, e := b.svc(t, role)
		if _, err := ask(c, walletv1.SubjP2P); err == nil {
			t.Errorf("%s reached p2p", role)
		}
		if !e.violation(walletv1.SubjP2P) {
			t.Errorf("%s: no violation: %v", role, e.list)
		}
	}
	if decide.Load() != 1 || claim.Load() != 1 || p2p.Load() != 0 {
		t.Fatalf("decide=%d claim=%d p2p=%d", decide.Load(), claim.Load(), p2p.Load())
	}
}

func TestOnlyThePanelReachesTheTgagentAdminSubjectsAndOnlyClientsCall(t *testing.T) {
	b := startBus(t)
	d, _ := b.svc(t, "tgagent")
	admin := answer(t, d, tgagentv1.SubjAdminLoginPhone, tgagentv1.SubjQueue)
	call := answer(t, d, tgagentv1.SubjCall, tgagentv1.SubjQueue)

	panel, pe := b.svc(t, "panel")
	if res, err := ask(panel, tgagentv1.SubjAdminLoginPhone); err != nil || res.Pong != 7 {
		t.Fatalf("panel: res=%+v err=%v", res, err)
	}
	if !pe.none() {
		t.Fatalf("panel: %v", pe.list)
	}
	// the panel does not hold the call subject
	if _, err := ask(panel, tgagentv1.SubjCall); err == nil || !pe.violation(tgagentv1.SubjCall) {
		t.Errorf("panel reached call: %v %v", err, pe.list)
	}
	client, ce := b.svc(t, "tgagent-client")
	if res, err := ask(client, tgagentv1.SubjCall); err != nil || res.Pong != 7 {
		t.Fatalf("client call: res=%+v err=%v", res, err)
	}
	if _, err := ask(client, tgagentv1.SubjAdminLoginPhone); err == nil || !ce.violation(tgagentv1.SubjAdminLoginPhone) {
		t.Errorf("client reached admin: %v %v", err, ce.list)
	}
	for _, role := range []string{"walletbot", "creatorbot", "adsbot", "product", "ads", "edge", "creator", "wallet", "memberbot"} {
		for _, subj := range []string{tgagentv1.SubjAdminLoginPhone, tgagentv1.SubjAdminLoginCode, tgagentv1.SubjCall} {
			c, e := b.svc(t, role)
			if _, err := ask(c, subj); err == nil {
				t.Errorf("%s reached %s", role, subj)
			}
			if !e.violation(subj) {
				t.Errorf("%s: no violation for %s: %v", role, subj, e.list)
			}
		}
	}
	// nobody else can listen to the login subjects (a plain subscription is refused)
	for _, role := range []string{"panel", "tgagent-client", "creator", "product"} {
		c, e := b.raw(t, role)
		_, _ = c.Subscribe(tgagentv1.SubjAdminLoginCode, func(*nats.Msg) {})
		c.Flush()
		time.Sleep(100 * time.Millisecond)
		if !e.violation(tgagentv1.SubjAdminLoginCode) {
			t.Errorf("%s may subscribe to a login subject: %v", role, e.list)
		}
	}
	if admin.Load() != 1 || call.Load() != 1 {
		t.Fatalf("admin=%d call=%d", admin.Load(), call.Load())
	}
}

// 14: version upgrades. Only creator commands an agent to upgrade or run a job,
// and only for its own server; only the panel asks creator for the rollout
// subjects, and no bot or product reaches either.
func TestOnlyCreatorUpgradesAndOnlyThePanelStartsRollouts(t *testing.T) {
	b := startBus(t)
	agent, _ := b.svc(t, "agent-s1")
	upgrade := answer(t, agent, agentv1.Subject("s1", agentv1.CmdUpgrade), agentv1.SubjQueue)
	job := answer(t, agent, agentv1.Subject("s1", agentv1.CmdJob), agentv1.SubjQueue)
	cr, _ := b.svc(t, "creator")
	startR := answer(t, cr, creatorv1.SubjAdminRolloutStart, creatorv1.SubjQueue)
	rollback := answer(t, cr, creatorv1.SubjAdminInstanceRollback, creatorv1.SubjQueue)

	// The intended paths work.
	creator, e := b.svc(t, "creator")
	for _, s := range []string{agentv1.Subject("s1", agentv1.CmdUpgrade), agentv1.Subject("s1", agentv1.CmdJob)} {
		if res, err := ask(creator, s); err != nil || res.Pong != 7 {
			t.Errorf("creator -> %s: res=%+v err=%v", s, res, err)
		}
	}
	if !e.none() {
		t.Errorf("creator: %v", e.list)
	}
	panel, pe := b.svc(t, "panel")
	for _, s := range []string{creatorv1.SubjAdminRolloutStart, creatorv1.SubjAdminInstanceRollback} {
		if res, err := ask(panel, s); err != nil || res.Pong != 7 {
			t.Errorf("panel -> %s: res=%+v err=%v", s, res, err)
		}
	}
	if !pe.none() {
		t.Errorf("panel: %v", pe.list)
	}

	// Nobody else reaches them.
	refused := []struct {
		who, subject string
	}{
		{"panel", agentv1.Subject("s1", agentv1.CmdUpgrade)},
		{"panel", agentv1.Subject("s1", agentv1.CmdJob)},
		{"product", agentv1.Subject("s1", agentv1.CmdUpgrade)},
		{"product", agentv1.Subject("s1", agentv1.CmdJob)},
		{"creatorbot", creatorv1.SubjAdminRolloutStart},
		{"creatorbot", creatorv1.SubjAdminInstanceRollback},
		{"product", creatorv1.SubjAdminRolloutStart},
		{"walletbot", creatorv1.SubjAdminInstanceRollback},
		{"adsbot", creatorv1.SubjAdminRolloutStart},
		{"edge", creatorv1.SubjAdminRolloutStart},
	}
	for _, r := range refused {
		nc, ce := b.svc(t, r.who)
		if _, err := ask(nc, r.subject); err == nil {
			t.Errorf("%s reached %s", r.who, r.subject)
		}
		if !ce.violation(r.subject) {
			t.Errorf("%s -> %s: no permission violation: %v", r.who, r.subject, ce.list)
		}
	}
	if upgrade.Load() != 1 || job.Load() != 1 || startR.Load() != 1 || rollback.Load() != 1 {
		t.Errorf("served upgrade=%d job=%d start=%d rollback=%d, want 1 each", upgrade.Load(), job.Load(), startR.Load(), rollback.Load())
	}

	// An agent hears upgrade for its own server only.
	other := agentv1.Subject("s2", agentv1.CmdUpgrade)
	nc, ae := b.raw(t, "agent-s1")
	if _, err := nc.QueueSubscribe(other, agentv1.SubjQueue, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if !ae.violation(other) {
		t.Fatalf("agent-s1 subscribed to %s: %v", other, ae.list)
	}
}

// 6: the pool's three queries and its event cross the real ACL as designed.
func TestThePoolSubjectsAreServedToAdsAndThePanelReachesThemThroughAds(t *testing.T) {
	b := startBus(t)
	bot, botErr := b.svc(t, "memberbot")
	for _, s := range []string{memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjAdminPool} {
		answer(t, bot, s, memberv1.SubjQueue)
	}
	ads, adsErr := b.svc(t, "ads")
	panel, panelErr := b.svc(t, "panel")
	for _, s := range []string{memberv1.SubjStanding, memberv1.SubjSuggest} {
		if res, err := ask(ads, s); err != nil || res.Pong != 7 {
			t.Fatalf("ads → %s: %+v %v", s, res, err)
		}
	}
	if res, err := ask(ads, memberv1.SubjAdminPool); err != nil || res.Pong != 7 {
		t.Fatalf("ads → pool (proxied for the panel): %+v %v", res, err)
	}
	// The panel asks ads, never the member bot.
	for _, s := range []string{adsv1.SubjReadiness, adsv1.SubjMemberPool} {
		answer(t, ads, s, adsv1.SubjQueue)
		if res, err := ask(panel, s); err != nil || res.Pong != 7 {
			t.Fatalf("panel → %s: %+v %v", s, res, err)
		}
	}
	if !botErr.none() || !adsErr.none() || !panelErr.none() {
		t.Fatalf("unexpected errors: %v %v %v", botErr.list, adsErr.list, panelErr.list)
	}

	if _, err := ask(panel, memberv1.SubjStanding); err == nil || !panelErr.violation(memberv1.SubjStanding) {
		t.Fatal("panel reached the member bot's standing query")
	}
	// The product cannot ask the operator's question, nor pose as the bot.
	product, prodErr := b.svc(t, "product")
	if _, err := ask(product, memberv1.SubjAdminPool); err == nil || !prodErr.violation(memberv1.SubjAdminPool) {
		t.Fatalf("product reached the pool view: %v", err)
	}
}

// 7: the standing event goes from the member bot to ads, in ads' queue only.
func TestTheStandingEventReachesAdsAndOnlyTheMemberBotMayPublishIt(t *testing.T) {
	b := startBus(t)
	adsNC, adsErr := b.raw(t, "ads")
	got := make(chan *nats.Msg, 2)
	if _, err := adsNC.QueueSubscribe(memberv1.SubjStandingChanged, adsv1.SubjQueue, func(m *nats.Msg) { got <- m }); err != nil {
		t.Fatal(err)
	}
	_ = adsNC.Flush()

	botNC, botErr := b.raw(t, "memberbot")
	if err := botNC.Publish(memberv1.SubjStandingChanged, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatalf("ads never heard the event: %v %v", adsErr.list, botErr.list)
	}

	prodNC, prodErr := b.raw(t, "product")
	_ = prodNC.Publish(memberv1.SubjStandingChanged, []byte(`{}`))
	_ = prodNC.Flush()
	if !prodErr.violation(memberv1.SubjStandingChanged) {
		t.Fatal("a product published the standing event")
	}
	if _, err := prodNC.Subscribe(memberv1.SubjStandingChanged, func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	_ = prodNC.Flush()
	if !prodErr.violation(memberv1.SubjStandingChanged) {
		t.Fatal("a product subscribed to the standing event")
	}
}
