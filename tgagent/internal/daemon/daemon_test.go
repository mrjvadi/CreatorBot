package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/audit"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/login"
	"github.com/mrjvadi/tgagent/internal/mcpserver"
	"github.com/mrjvadi/tgagent/internal/remote"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

const master = "test-master-secret"

const (
	seedPhone = "989123334455"
	seedCode  = "81234"
	seedPass  = "Zebra-2FA-secret!"
	seedHash  = "feedfacefeedfacefeedfacefeedface"
	seedMsg   = "SEEDED-MESSAGE-TEXT-7731"
)

// ── fake Telegram ──────────────────────────────────────────────────────────

type fakeRPC struct {
	agent.RPC
	mu      sync.Mutex
	sent    int
	block   chan struct{} // when non-nil, history blocks until closed
	entered chan struct{}
}

func (f *fakeRPC) ContactsResolveUsername(_ context.Context, r *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error) {
	switch r.Username {
	case "TestBot":
		return &tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: 100}, Users: []tg.UserClass{&tg.User{ID: 100, AccessHash: 1, Bot: true, Username: "TestBot"}}}, nil
	case "alice":
		return &tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: 200}, Users: []tg.UserClass{&tg.User{ID: 200, AccessHash: 2, Username: "alice"}}}, nil
	}
	return nil, tgerr.New(400, "USERNAME_NOT_OCCUPIED")
}

func (f *fakeRPC) MessagesGetHistory(ctx context.Context, _ *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error) {
	if f.block != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
		select {
		case <-f.block:
		case <-ctx.Done():
		}
	}
	return &tg.MessagesMessages{Messages: []tg.MessageClass{
		&tg.Message{ID: 1, Message: seedMsg, PeerID: &tg.PeerUser{UserID: 100}, FromID: &tg.PeerUser{UserID: 100}}}}, nil
}

func (f *fakeRPC) MessagesSendMessage(_ context.Context, r *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
	f.mu.Lock()
	f.sent++
	f.mu.Unlock()
	return &tg.UpdateShortSentMessage{ID: 9}, nil
}

type loginBackend struct {
	h        home.Home
	needPass bool
	signErr  error
	sendErr  error
	qrAt     int
	qrCalls  int
}

func (b *loginBackend) SendCode(context.Context, string) (string, error) { return "h", b.sendErr }
func (b *loginBackend) SignIn(_ context.Context, phone, code, _ string) error {
	if b.signErr != nil {
		e := b.signErr
		b.signErr = nil
		return e
	}
	if b.needPass {
		return login.ErrPasswordNeeded
	}
	return nil
}
func (b *loginBackend) Password(context.Context, string) error { return nil }
func (b *loginBackend) QR(context.Context) (login.QRState, error) {
	b.qrCalls++
	if b.qrAt > 0 && b.qrCalls >= b.qrAt {
		return login.QRState{Accepted: true}, nil
	}
	return login.QRState{URL: "tg://login?token=abc"}, nil
}
func (b *loginBackend) Me(context.Context) (login.Identity, error) {
	return login.Identity{ID: 555, Username: "owner", Name: "Owner Person"}, nil
}
func (b *loginBackend) Commit(uid int64) error {
	return os.WriteFile(b.h.Path("session.enc"), []byte("sealed"), 0o600)
}
func (b *loginBackend) Close() {}

// ── environment ────────────────────────────────────────────────────────────

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logBuf) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type env struct {
	t        *testing.T
	d        *Daemon
	store    accounts.Store
	panel    *natsx.Conn
	client   *natsx.Conn
	logs     *logBuf
	replies  []string
	rpc      *fakeRPC
	be       *loginBackend
	now      time.Time
	nowMu    sync.Mutex
	logout   func(context.Context) error
	connects int
}

func natsBin(t *testing.T) string {
	for _, c := range []string{os.Getenv("NATS_SERVER_BIN"), "/tmp/claude-1000/-home-javad-Desktop-my-projct-git-home-claude-CreatorBotV3/b63d4c55-9c25-496d-a532-29af62cda4f8/scratchpad/bin/nats-server"} {
		if c != "" {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	}
	if p, err := exec.LookPath("nats-server"); err == nil {
		return p
	}
	t.Skip("nats-server binary not found (set NATS_SERVER_BIN)")
	return ""
}

func startNATS(t *testing.T) string {
	t.Helper()
	bin := natsBin(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback")
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start nats-server")
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond); err == nil {
			c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not start")
	return ""
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := startNATS(t)
	e := &env{t: t, logs: &logBuf{}, rpc: &fakeRPC{}, be: &loginBackend{}, now: time.Unix(1_800_000_000, 0)}
	e.store = accounts.Store{Root: home.Home{Dir: t.TempDir() + "/data"}}
	if err := e.store.Ensure(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(e.logs, nil))
	nowFn := func() time.Time { e.nowMu.Lock(); defer e.nowMu.Unlock(); return e.now }
	mgr := login.NewManager(e.store, func(_ context.Context, h home.Home, p login.Params) (login.Backend, error) {
		e.be.h = h
		os.WriteFile(h.Path("key"), []byte("k"), 0o600)
		return e.be, nil
	}, 5*time.Minute)
	mgr.Now = nowFn
	e.d = New(Config{Store: e.store, Master: master, Logins: mgr, Idle: 10 * time.Minute, Now: nowFn, Log: log,
		Connector: func(_ context.Context, name string, h home.Home) (*Conn, error) {
			e.connects++
			g := guard.New(time.Minute)
			g.Sleep = func(context.Context, time.Duration) error { return nil }
			g.Rates = map[guard.Class]guard.Rate{guard.Read: {Burst: 1000, Every: time.Millisecond}, guard.Write: {Burst: 1000, Every: time.Millisecond}}
			a := agent.New(agent.Config{RPC: e.rpc, Self: agent.SelfInfo{ID: 1, Username: "me_user", FirstName: "Me"},
				PolicyFn: e.d.PolicyFn(h), Home: h, Guard: g, Recipients: guard.NewRecipients(h, 10), Audit: audit.New(h)})
			return &Conn{Agent: a, Close: func() {}, LogOut: func(ctx context.Context) error {
				if e.logout != nil {
					return e.logout(ctx)
				}
				return nil
			}}, nil
		}})
	srv, err := natsx.Connect(url, "tgagentd-test", log)
	if err != nil {
		t.Fatal(err)
	}
	for subj, h := range e.d.Handlers() {
		if err := srv.QueueRespond(subj, tgagentv1.SubjQueue, h); err != nil {
			t.Fatal(err)
		}
	}
	e.panel, _ = natsx.Connect(url, "panel-test", log)
	e.client, _ = natsx.Connect(url, "client-test", log)
	t.Cleanup(func() { e.panel.Close(); e.client.Close(); srv.Close(); e.d.Close() })
	return e
}

func caller(id string) tgagentv1.Caller {
	return tgagentv1.Caller{ServiceID: id, ServiceKey: servicekey.Derive(master, id)}
}

func panelAdmin() tgagentv1.Admin { return tgagentv1.Admin{Caller: caller("panel"), Actor: 4242} }

// ask sends a request and returns the raw result JSON and the error.
func (e *env) ask(c *natsx.Conn, subject string, req any) (json.RawMessage, *errorsv1.Error) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := natsx.Request[any, json.RawMessage](ctx, c, subject, req)
	if err != nil {
		e.replies = append(e.replies, err.Error())
		ee, _ := err.(*errorsv1.Error)
		if ee == nil {
			e.t.Fatalf("%s: transport error %v", subject, err)
		}
		return nil, ee
	}
	e.replies = append(e.replies, string(res))
	return res, nil
}

func reason(e *errorsv1.Error) string {
	if e == nil {
		return ""
	}
	return errorsv1.Reason(e)
}

func (e *env) adminOK(subject string, req any, out any) {
	e.t.Helper()
	raw, err := e.ask(e.panel, subject, req)
	if err != nil {
		e.t.Fatalf("%s: %v", subject, err)
	}
	if out != nil {
		if jerr := json.Unmarshal(raw, out); jerr != nil {
			e.t.Fatal(jerr)
		}
	}
}

// addAccount makes a logged-in account with the given callers/allow policy.
func (e *env) addAccount(name string, callers, allow []string) {
	e.t.Helper()
	h, err := e.store.Create(name)
	if err != nil {
		e.t.Fatal(err)
	}
	os.WriteFile(h.Path("session.enc"), []byte("sealed"), 0o600)
	e.adminOK(tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: name,
		Policy: tgagentv1.Policy{WriteAllow: allow, Callers: callers}}, nil)
}

func (e *env) call(c *natsx.Conn, id, account, tool string, args any) (map[string]any, *errorsv1.Error) {
	e.t.Helper()
	raw, _ := json.Marshal(args)
	res, err := e.ask(c, tgagentv1.SubjCall, tgagentv1.CallRequest{Caller: caller(id), Account: account, Tool: tool, Args: raw})
	if err != nil {
		return nil, err
	}
	var rep tgagentv1.CallReply
	json.Unmarshal(res, &rep)
	var out map[string]any
	json.Unmarshal(rep.Result, &out)
	return out, nil
}

// ── tests ──────────────────────────────────────────────────────────────────

func TestLoginOverNATSWithTwoFactorLeaksNothing(t *testing.T) {
	e := newEnv(t)
	e.be.needPass = true
	var st tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "main", APIID: 4321, APIHash: seedHash,
		Proxy: "socks5://u:proxysecret@127.0.0.1:2080", Method: tgagentv1.LoginMethodPhone}, &st)
	if st.Step != tgagentv1.StepPhone || st.FlowID == "" {
		t.Fatalf("%+v", st)
	}
	step := func(subj string, r tgagentv1.LoginStepRequest) tgagentv1.LoginReply {
		r.Admin, r.FlowID = panelAdmin(), st.FlowID
		var out tgagentv1.LoginReply
		e.adminOK(subj, r, &out)
		return out
	}
	if s := step(tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Phone: "+" + seedPhone}); s.Step != tgagentv1.StepCode {
		t.Fatalf("%+v", s)
	}
	if s := step(tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Code: seedCode}); s.Step != tgagentv1.StepPassword {
		t.Fatalf("%+v", s)
	}
	s := step(tgagentv1.SubjAdminLoginPassword, tgagentv1.LoginStepRequest{Password: seedPass})
	if s.Step != tgagentv1.StepDone || !strings.Contains(s.Display, "@owner") {
		t.Fatalf("%+v", s)
	}
	// The flow is over: a further step finds nothing.
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: st.FlowID, Code: seedCode}); reason(err) != tgagentv1.ReasonNoFlow {
		t.Fatalf("%v", err)
	}
	var list tgagentv1.AccountsReply
	e.adminOK(tgagentv1.SubjAdminAccounts, tgagentv1.AccountsRequest{Admin: panelAdmin()}, &list)
	if len(list.Accounts) != 1 || !list.Accounts[0].LoggedIn || list.Accounts[0].Username != "owner" || !list.Accounts[0].ProxySet {
		t.Fatalf("%+v", list.Accounts)
	}
	var acc tgagentv1.AccountReply
	e.adminOK(tgagentv1.SubjAdminAccount, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "main"}, &acc)
	if acc.Proxy != "socks5://***@127.0.0.1:2080" {
		t.Fatalf("proxy not masked: %q", acc.Proxy)
	}
	// Audit: "account added" with the operator, without the phone.
	var au tgagentv1.AuditReply
	e.adminOK(tgagentv1.SubjAdminAudit, tgagentv1.AuditRequest{Admin: panelAdmin(), Name: "main"}, &au)
	found := false
	for _, x := range au.Entries {
		found = found || (x.Tool == "admin:account_added" && x.Actor == 4242)
	}
	if !found {
		t.Fatalf("no account_added audit: %+v", au.Entries)
	}
	h, _ := e.store.Home("main")
	rawAudit, _ := os.ReadFile(h.Path("audit.log"))
	all := strings.Join(e.replies, "\n") + e.logs.String() + string(rawAudit)
	rootAudit, _ := os.ReadFile(e.store.Root.Path("audit.log"))
	all += string(rootAudit)
	for _, secret := range []string{seedPhone, seedCode, seedPass, seedHash, "proxysecret"} {
		if strings.Contains(all, secret) {
			t.Fatalf("secret %q found in a reply, log or audit line", secret)
		}
	}
}

func TestLoginStepErrorsAreReasonedAndRecoverable(t *testing.T) {
	e := newEnv(t)
	var st tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "a", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodPhone}, &st)
	do := func(subj string, r tgagentv1.LoginStepRequest) tgagentv1.LoginReply {
		r.Admin, r.FlowID = panelAdmin(), st.FlowID
		var out tgagentv1.LoginReply
		e.adminOK(subj, r, &out)
		return out
	}
	e.be.sendErr = tgerr.New(420, "FLOOD_WAIT_33")
	s := do(tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Phone: seedPhone})
	if s.Step != tgagentv1.StepPhone || s.Error == nil || s.Error.Reason != "flood_wait" || s.Error.RetryAfterSeconds != 33 {
		t.Fatalf("%+v", s.Error)
	}
	e.be.sendErr = nil
	do(tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Phone: seedPhone})
	e.be.signErr = tgerr.New(400, "PHONE_CODE_INVALID")
	s = do(tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Code: "11111"})
	if s.Step != tgagentv1.StepCode || s.Error == nil || s.Error.Reason != "code_invalid" {
		t.Fatalf("%+v", s)
	}
	e.be.signErr = tgerr.New(400, "PHONE_CODE_EXPIRED")
	s = do(tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Code: "22222"})
	if s.Step != tgagentv1.StepPhone || s.Error.Reason != "code_expired" {
		t.Fatalf("%+v", s)
	}
	do(tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Phone: seedPhone})
	if s = do(tgagentv1.SubjAdminLoginCode, tgagentv1.LoginStepRequest{Code: seedCode}); s.Step != tgagentv1.StepDone {
		t.Fatalf("%+v", s)
	}
}

func TestQRLoginAndConcurrentLoginRefused(t *testing.T) {
	e := newEnv(t)
	e.be.qrAt = 3
	var st tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "q", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodQR}, &st)
	if st.Step != tgagentv1.StepQR || !strings.HasPrefix(st.QRURL, "tg://login?token=") {
		t.Fatalf("%+v", st)
	}
	// One login per account at a time.
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "q", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodPhone}); reason(err) != tgagentv1.ReasonFlowBusy {
		t.Fatalf("%v", err)
	}
	for i := 0; i < 6 && st.Step != tgagentv1.StepDone; i++ {
		e.nowMu.Lock()
		e.now = e.now.Add(2 * time.Second)
		e.nowMu.Unlock()
		e.adminOK(tgagentv1.SubjAdminLoginQR, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: st.FlowID}, &st)
	}
	if st.Step != tgagentv1.StepDone {
		t.Fatalf("%+v", st)
	}
}

func TestAbandonedAndCancelledFlowsLeaveNothing(t *testing.T) {
	e := newEnv(t)
	var a, c tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "abandon", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodPhone}, &a)
	e.adminOK(tgagentv1.SubjAdminLoginStart, tgagentv1.LoginStartRequest{Admin: panelAdmin(), Name: "cancel", APIID: 1, APIHash: seedHash, Method: tgagentv1.LoginMethodPhone}, &c)
	var x tgagentv1.LoginReply
	e.adminOK(tgagentv1.SubjAdminLoginCancel, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: c.FlowID}, &x)
	if x.Step != tgagentv1.StepCancelled || e.store.Exists("cancel") {
		t.Fatalf("cancel left files: %+v", x)
	}
	e.nowMu.Lock()
	e.now = e.now.Add(6 * time.Minute)
	e.nowMu.Unlock()
	e.d.Sweep()
	if e.store.Exists("abandon") {
		t.Fatal("abandoned flow left its directory")
	}
	if _, err := os.Stat(filepath.Join(e.store.Root.Dir, "accounts", "abandon")); !os.IsNotExist(err) {
		t.Fatal("files left")
	}
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminLoginPhone, tgagentv1.LoginStepRequest{Admin: panelAdmin(), FlowID: a.FlowID, Phone: seedPhone}); reason(err) != tgagentv1.ReasonNoFlow {
		t.Fatalf("%v", err)
	}
	if names, _ := e.store.List(); len(names) != 0 {
		t.Fatalf("accounts left: %v", names)
	}
}

func TestEveryAdminSubjectRefusesNonPanelAndMissingActor(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", nil, nil)
	body := func(c tgagentv1.Caller, actor int64) map[string]any {
		return map[string]any{"caller": c, "actor": actor, "name": "main", "confirm": "main", "flow_id": "x",
			"api_id": 1, "api_hash": seedHash, "method": "phone", "policy": tgagentv1.Policy{WriteAllow: []string{"me"}}}
	}
	for _, subj := range tgagentv1.AdminSubjects() {
		// A trusted service that is not the panel (valid key, wrong role).
		if _, err := e.ask(e.client, subj, body(caller("creator"), 1)); reason(err) != tgagentv1.ReasonNotAdmin {
			t.Errorf("%s: non-panel got %v", subj, err)
		}
		// A forged key for "panel".
		forged := tgagentv1.Caller{ServiceID: "panel", ServiceKey: "deadbeef"}
		if _, err := e.ask(e.client, subj, body(forged, 1)); reason(err) != tgagentv1.ReasonCallerNotAllowed {
			t.Errorf("%s: forged key got %v", subj, err)
		}
		// The panel without an actor.
		if _, err := e.ask(e.panel, subj, body(caller("panel"), 0)); reason(err) != tgagentv1.ReasonActorRequired {
			t.Errorf("%s: missing actor got %v", subj, err)
		}
	}
	if !e.store.Exists("main") {
		t.Fatal("a refused request changed state")
	}
}

func TestCallAuthorization(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me", "@TestBot"})

	// A service that is not listed is refused, for reads as well as writes.
	for _, tool := range []string{"get_me", "read_messages"} {
		_, err := e.call(e.client, "wallet", "main", tool, map[string]any{"peer": "@TestBot"})
		if reason(err) != tgagentv1.ReasonCallerNotAllowed {
			t.Errorf("%s by unlisted caller: %v", tool, err)
		}
	}
	if _, err := e.call(e.client, "wallet", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "x"}); reason(err) != tgagentv1.ReasonCallerNotAllowed || e.rpc.sent != 0 {
		t.Fatalf("%v sent=%d", err, e.rpc.sent)
	}
	// A bad key is refused the same way.
	raw, _ := json.Marshal(map[string]any{})
	if _, err := e.ask(e.client, tgagentv1.SubjCall, tgagentv1.CallRequest{Caller: tgagentv1.Caller{ServiceID: "tgagent-mcp", ServiceKey: "nope"}, Account: "main", Tool: "get_me", Args: raw}); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("%v", err)
	}
	// The listed caller reads; Telegram content is marked untrusted.
	out, err := e.call(e.client, "tgagent-mcp", "main", "read_messages", map[string]any{"peer": "@TestBot"})
	if err != nil || out["untrusted"] != true || !strings.Contains(fmt.Sprint(out["messages"]), seedMsg) {
		t.Fatalf("%v %v", out, err)
	}
	// Writes pass write_allow: bot ok, person refused (policy_refused reason).
	if _, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@TestBot", "text": "hi"}); err != nil {
		t.Fatalf("allowed write: %v", err)
	}
	_, err = e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "@alice", "text": "hi"})
	if reason(err) != toolerr.PolicyRefused || e.rpc.sent != 1 {
		t.Fatalf("write outside write_allow: %v sent=%d", err, e.rpc.sent)
	}
	// Unknown tool / account / not logged in.
	if _, err := e.call(e.client, "tgagent-mcp", "main", "export_session", nil); reason(err) != tgagentv1.ReasonUnknownTool {
		t.Fatalf("%v", err)
	}
	if _, err := e.call(e.client, "tgagent-mcp", "ghost", "get_me", nil); reason(err) != tgagentv1.ReasonAccountNotFound {
		t.Fatalf("%v", err)
	}
	h, _ := e.store.Create("fresh")
	_ = h
	e.adminOK(tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: "fresh", Policy: tgagentv1.Policy{WriteAllow: []string{"me"}, Callers: []string{"tgagent-mcp"}}}, nil)
	if _, err := e.call(e.client, "tgagent-mcp", "fresh", "get_me", nil); reason(err) != tgagentv1.ReasonNotLoggedIn {
		t.Fatalf("%v", err)
	}
	// Default policy: callers empty, so nobody may use a new account.
	e.store.Create("nobody")
	os.WriteFile(filepath.Join(e.store.Root.Dir, "accounts", "nobody", "session.enc"), []byte("x"), 0o600)
	if _, err := e.call(e.client, "tgagent-mcp", "nobody", "get_me", nil); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("default must allow no caller: %v", err)
	}
	// The audit trail names the service and never the text.
	var au tgagentv1.AuditReply
	e.adminOK(tgagentv1.SubjAdminAudit, tgagentv1.AuditRequest{Admin: panelAdmin(), Name: "main"}, &au)
	sawCaller := false
	for _, x := range au.Entries {
		sawCaller = sawCaller || x.Caller == "tgagent-mcp"
	}
	h2, _ := e.store.Home("main")
	rawAudit, _ := os.ReadFile(h2.Path("audit.log"))
	if !sawCaller || strings.Contains(string(rawAudit), seedMsg) {
		t.Fatalf("audit: caller=%v\n%s", sawCaller, rawAudit)
	}
}

func TestFloodStateIsReportedInTheAccountList(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"*"})
	e.rpc.block = nil
	// Force a flood by making the fake return one.
	e.d.cfg.Connector = func(_ context.Context, _ string, h home.Home) (*Conn, error) {
		a := agent.New(agent.Config{RPC: floodRPC{}, Self: agent.SelfInfo{ID: 1}, PolicyFn: e.d.PolicyFn(h), Home: h,
			Guard: guard.New(time.Second), Recipients: guard.NewRecipients(h, 10), Audit: audit.New(h)})
		return &Conn{Agent: a, Close: func() {}}, nil
	}
	_, err := e.call(e.client, "tgagent-mcp", "main", "send_message", map[string]any{"peer": "me", "text": "x"})
	if reason(err) != toolerr.FloodWait || err.Details[tgagentv1.DetailRetryAfter] != "600" {
		t.Fatalf("%v", err)
	}
	var list tgagentv1.AccountsReply
	e.adminOK(tgagentv1.SubjAdminAccounts, tgagentv1.AccountsRequest{Admin: panelAdmin()}, &list)
	if list.Accounts[0].FloodUntil == nil || list.Accounts[0].LastUsed == nil {
		t.Fatalf("%+v", list.Accounts[0])
	}
}

type floodRPC struct{ agent.RPC }

func (floodRPC) MessagesSendMessage(context.Context, *tg.MessagesSendMessageRequest) (tg.UpdatesClass, error) {
	return nil, tgerr.New(420, "FLOOD_WAIT_600")
}

func TestRemoveIsRefusedWhileACallIsInFlight(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me"})
	e.rpc.block = make(chan struct{})
	e.rpc.entered = make(chan struct{}, 1)
	done := make(chan *errorsv1.Error, 1)
	go func() {
		_, err := e.call(e.client, "tgagent-mcp", "main", "read_messages", map[string]any{"peer": "@TestBot"})
		done <- err
	}()
	select {
	case <-e.rpc.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("call never reached Telegram")
	}
	rm := tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "main", Confirm: "main"}
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminRemove, rm); reason(err) != tgagentv1.ReasonInUse {
		t.Fatalf("remove during a call: %v", err)
	}
	if !e.store.Exists("main") {
		t.Fatal("removed during a call")
	}
	close(e.rpc.block)
	if err := <-done; err != nil {
		t.Fatalf("in-flight call broke: %v", err)
	}
	// Now it goes: logOut is attempted first, then the directory is deleted.
	loggedOut := false
	e.logout = func(context.Context) error { loggedOut = true; return nil }
	e.adminOK(tgagentv1.SubjAdminRemove, rm, nil)
	if !loggedOut || e.store.Exists("main") {
		t.Fatalf("loggedOut=%v exists=%v", loggedOut, e.store.Exists("main"))
	}
	// Wrong confirmation never reaches the daemon's state change.
	e.addAccount("two", nil, nil)
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminRemove, tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "two", Confirm: "nope"}); reason(err) != tgagentv1.ReasonInvalidInput {
		t.Fatalf("%v", err)
	}
	// logOut failure keeps the account unless local_only.
	e.logout = func(context.Context) error { return fmt.Errorf("down") }
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminRemove, tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "two", Confirm: "two"}); reason(err) != tgagentv1.ReasonLogoutFailed || !e.store.Exists("two") {
		t.Fatalf("%v", err)
	}
	e.adminOK(tgagentv1.SubjAdminRemove, tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "two", Confirm: "two", LocalOnly: true}, nil)
	if e.store.Exists("two") {
		t.Fatal("local_only did not remove")
	}
}

func TestRemoveRefusedWhenAnotherProcessHoldsTheAccount(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", nil, nil)
	h, _ := e.store.Home("main")
	l, _ := h.Lock() // e.g. a local `tgagent mcp`
	defer l.Close()
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminRemove, tgagentv1.RemoveRequest{Admin: panelAdmin(), Name: "main", Confirm: "main"}); reason(err) != tgagentv1.ReasonAccountBusy {
		t.Fatalf("%v", err)
	}
	e.adminOK(tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: "main", Policy: tgagentv1.Policy{WriteAllow: []string{"me"}, Callers: []string{"tgagent-mcp"}}}, nil)
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); reason(err) != tgagentv1.ReasonAccountBusy {
		t.Fatalf("call while locked elsewhere: %v", err)
	}
}

func TestIdleDisconnectAndLazyReconnect(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me"})
	if e.d.Connected("main") {
		t.Fatal("connected before any call (must be lazy)")
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); err != nil {
		t.Fatal(err)
	}
	if !e.d.Connected("main") || e.connects != 1 {
		t.Fatalf("connected=%v connects=%d", e.d.Connected("main"), e.connects)
	}
	e.nowMu.Lock()
	e.now = e.now.Add(11 * time.Minute)
	e.nowMu.Unlock()
	e.d.Sweep()
	if e.d.Connected("main") {
		t.Fatal("idle connection kept")
	}
	// Lock was released with the connection, and the next call reconnects.
	h, _ := e.store.Home("main")
	if l, err := h.Lock(); err != nil {
		t.Fatalf("lock still held after idle disconnect: %v", err)
	} else {
		l.Close()
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); err != nil || e.connects != 2 {
		t.Fatalf("%v connects=%d", err, e.connects)
	}
}

func TestPolicyOverNATSValidatesAndPersists(t *testing.T) {
	e := newEnv(t)
	e.store.Create("main")
	var g tgagentv1.PolicyGetReply
	e.adminOK(tgagentv1.SubjAdminPolicyGet, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "main"}, &g)
	if len(g.Policy.WriteAllow) != 1 || g.Policy.WriteAllow[0] != "me" || len(g.Policy.Callers) != 0 || !g.IsDefault {
		t.Fatalf("%+v", g)
	}
	bad := []tgagentv1.Policy{
		{WriteAllow: []string{"../x"}}, {WriteAllow: []string{"me"}, Callers: []string{"Bad Name"}},
		{WriteAllow: []string{"me"}, Callers: []string{"bot_123"}}, {WriteAllow: []string{"me"}, MaxNewRecipientsPerDay: 5000},
	}
	for i, p := range bad {
		if _, err := e.ask(e.panel, tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: "main", Policy: p}); reason(err) != tgagentv1.ReasonInvalidInput {
			t.Errorf("case %d: %v", i, err)
		}
	}
	e.adminOK(tgagentv1.SubjAdminPolicySet, tgagentv1.PolicySetRequest{Admin: panelAdmin(), Name: "main",
		Policy: tgagentv1.Policy{WriteAllow: []string{"me", "@our_walletbot_test"}, Callers: []string{"tgagent-mcp", "creator"}, MaxNewRecipientsPerDay: 4}}, &g)
	e.adminOK(tgagentv1.SubjAdminPolicyGet, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "main"}, &g)
	if len(g.Policy.WriteAllow) != 2 || len(g.Policy.Callers) != 2 || g.Policy.MaxNewRecipientsPerDay != 4 || g.IsDefault {
		t.Fatalf("%+v", g)
	}
}

func TestAuditPaging(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me"})
	h, _ := e.store.Home("main")
	lg := audit.New(h)
	for i := 0; i < 25; i++ {
		lg.Log(audit.Entry{Time: e.now.Add(time.Duration(i) * time.Second), Tool: fmt.Sprintf("t%02d", i), Outcome: "ok"})
	}
	var p1, p2 tgagentv1.AuditReply
	e.adminOK(tgagentv1.SubjAdminAudit, tgagentv1.AuditRequest{Admin: panelAdmin(), Name: "main", Limit: 10}, &p1)
	if len(p1.Entries) != 10 || p1.NextOffset != 10 || p1.Entries[0].Tool != "t24" {
		t.Fatalf("%+v", p1)
	}
	e.adminOK(tgagentv1.SubjAdminAudit, tgagentv1.AuditRequest{Admin: panelAdmin(), Name: "main", Limit: 100, Offset: 10}, &p2)
	if len(p2.Entries) != 16 || p2.NextOffset != 0 { // 15 left + the policy_set entry written by addAccount
		t.Fatalf("%d next=%d", len(p2.Entries), p2.NextOffset)
	}
}

func TestAccountTestConnects(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", nil, nil)
	var r tgagentv1.TestReply
	e.adminOK(tgagentv1.SubjAdminTest, tgagentv1.AccountRequest{Admin: panelAdmin(), Name: "main"}, &r)
	if !r.OK || r.UserID != 1 || r.Username != "me_user" {
		t.Fatalf("%+v", r)
	}
}

func TestEmptyMasterSecretRefusesEverything(t *testing.T) {
	e := newEnv(t)
	e.d.cfg.Master = ""
	if _, err := e.ask(e.panel, tgagentv1.SubjAdminAccounts, tgagentv1.AccountsRequest{Admin: panelAdmin()}); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("%v", err)
	}
	if _, err := e.call(e.client, "tgagent-mcp", "main", "get_me", nil); reason(err) != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("%v", err)
	}
}

// The MCP server backed by the remote client exposes the same tools as the
// local one and runs them through the daemon.
func TestRemoteMCPClientThroughNATS(t *testing.T) {
	e := newEnv(t)
	e.addAccount("main", []string{"tgagent-mcp"}, []string{"me", "@TestBot"})
	rc := remote.New(e.client, caller("tgagent-mcp"), "main")
	local := agent.New(agent.Config{Guard: guard.New(0)})
	if len(rc.Tools()) != len(local.Tools()) {
		t.Fatalf("tool lists differ: %d vs %d", len(rc.Tools()), len(local.Tools()))
	}
	for i := range rc.Tools() {
		if rc.Tools()[i].Name != local.Tools()[i].Name || rc.Tools()[i].Write != local.Tools()[i].Write {
			t.Fatalf("tool %d differs", i)
		}
	}
	srv := mcpserver.New(rc, "test")
	ct, st := mcpTransports()
	ss, err := srv.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := newMCPClient().Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(context.Background(), callParams("read_messages", map[string]any{"peer": "@TestBot"}))
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if txt := resultText(res); !strings.Contains(txt, seedMsg) || !strings.Contains(txt, `"untrusted":true`) {
		t.Fatalf("%s", txt)
	}
	res, _ = cs.CallTool(context.Background(), callParams("send_message", map[string]any{"peer": "@alice", "text": "x"}))
	if !res.IsError || !strings.Contains(resultText(res), "policy_refused") {
		t.Fatalf("%s", resultText(res))
	}
	// A client whose service id is not listed gets the refusal through MCP too.
	rc2 := remote.New(e.client, caller("stranger"), "main")
	if _, terr := rc2.Call(context.Background(), "get_me", nil); terr == nil || terr.Code != tgagentv1.ReasonCallerNotAllowed {
		t.Fatalf("%v", terr)
	}
}
