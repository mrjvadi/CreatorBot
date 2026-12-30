package api_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/products/kit/pgstore/testdb"

	"github.com/mrjvadi/aigate/internal/api"
	"github.com/mrjvadi/aigate/internal/chat"
	"github.com/mrjvadi/aigate/internal/fakes"
	"github.com/mrjvadi/aigate/internal/holds"
	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
	"github.com/mrjvadi/aigate/migrations"
)

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func startNATS(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command("nats-server", "-a", "127.0.0.1", "-p", strconv.Itoa(port))
	if err := cmd.Start(); err != nil {
		t.Fatalf("nats-server: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	url := "nats://127.0.0.1:" + strconv.Itoa(port)
	for range 100 {
		if c, err := nats.Connect(url); err == nil {
			c.Close()
			return url
		}
		<-time.After(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not start")
	return ""
}

func connect(t *testing.T, url string, log *slog.Logger) *natsx.Conn {
	t.Helper()
	c, err := natsx.Connect(url, "test", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func serve[Req, Res any](t *testing.T, c *natsx.Conn, subject string, fn func(context.Context, Req) (Res, error)) {
	t.Helper()
	err := c.QueueRespond(subject, "fake", func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return nil, err
		}
		res, err := fn(ctx, req)
		if err != nil {
			e := errorsv1.New(errorsv1.CodeInternal, "x")
			if errors.Is(err, platform.ErrInsufficient) {
				e = errorsv1.New(errorsv1.CodeFailedPrecondition, "x").WithReason(walletv1.ReasonInsufficientFunds)
			} else if errors.Is(err, platform.ErrNotOwned) {
				e = errorsv1.New(errorsv1.CodeNotFound, "x")
			}
			return errorsv1.Fail[Res](e), nil
		}
		return errorsv1.Ok(res), nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// servePlatform puts the fake wallet and creator behind their real subjects.
func servePlatform(t *testing.T, c *natsx.Conn, w *fakes.Wallet, cr *fakes.Creator) {
	t.Helper()
	serve(t, c, creatorv1.SubjInstance, func(ctx context.Context, r creatorv1.InstanceRequest) (creatorv1.Instance, error) {
		in, err := cr.Instance(ctx, r.Instance, r.User)
		return creatorv1.Instance{ID: r.Instance, User: in.Owner, Desired: "running"}, err
	})
	serve(t, c, walletv1.SubjHold, func(ctx context.Context, r walletv1.HoldRequest) (walletv1.HoldReply, error) {
		if err := r.Validate(); err != nil {
			return walletv1.HoldReply{}, err
		}
		return walletv1.HoldReply{}, w.Hold(ctx, r.HoldID, r.Party.String(), r.Amount.Amount().Minor())
	})
	serve(t, c, walletv1.SubjCapture, func(ctx context.Context, r walletv1.CaptureRequest) (walletv1.HoldReply, error) {
		if err := r.Validate(); err != nil || r.Destination.String() != "system:revenue" {
			return walletv1.HoldReply{}, platform.ErrNotOwned
		}
		return walletv1.HoldReply{}, w.Capture(ctx, r.HoldID, r.Amount.Amount().Minor())
	})
	serve(t, c, walletv1.SubjRelease, func(ctx context.Context, r walletv1.ReleaseRequest) (walletv1.HoldReply, error) {
		return walletv1.HoldReply{}, w.Release(ctx, r.HoldID)
	})
	serve(t, c, walletv1.SubjBalance, func(ctx context.Context, r walletv1.BalanceRequest) (walletv1.BalanceReply, error) {
		n, err := w.Balance(ctx, r.Party.String())
		ton := moneyv1.MustNew(moneyv1.AssetTON, n)
		return walletv1.BalanceReply{PerAsset: []moneyv1.Amount{ton}, Spendable: ton, Withdrawable: ton}, err
	})
}

func ask[Req, Res any](c *natsx.Conn, subject string, req Req) (Res, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return natsx.Request[Req, Res](ctx, c, subject, req)
}

func TestAChatOverTheBusFromSwitchOnToCapture(t *testing.T) {
	logs := &safeBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db := testdb.New(t, testdb.Spec{Product: "aigate", EnvOwner: "AIGATE_TEST_OWNER_DSN",
		AppRole: "aigate_app", FS: migrations.FS, ProbeTable: "settings"})
	st, err := store.Open(context.Background(), db.AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	url := startNATS(t)
	wallet, creator, up := fakes.NewWallet(), fakes.NewCreator(), fakes.NewUpstream(t)
	wallet.Set("user:1", 1_000_000_000)
	creator.Add("bot-a", "user:1")
	servePlatform(t, connect(t, url, log), wallet, creator)

	conn := connect(t, url, log)
	clock := time.Now
	remote := platform.Wallet{Conn: conn, Caller: walletv1.Caller{ServiceID: "aigate", ServiceKey: "k"}, Revenue: "system:revenue"}
	models := upstream.NewClient([]upstream.Endpoint{{Name: "or", Kind: upstream.KindOpenRouter, BaseURL: up.URL, APIKey: "sk-secret"}},
		5*time.Second, clock)
	keeper := &holds.Keeper{Store: st, Wallet: remote, Step: 100_000_000, MaxAge: time.Nanosecond, Now: clock, Log: log}
	svc := chat.New(chat.Deps{Store: st, Balances: remote, Keeper: keeper, Upstream: models, HoldAge: time.Hour, Now: clock, Log: log,
		Creator: platform.Creator{Conn: conn, Caller: creatorv1.Caller{ServiceID: "aigate", ServiceKey: "k"}}})
	srv := &api.Server{Chat: svc, Admin: st, Knows: models.Knows, Now: clock, Log: log}
	if err := srv.Register(conn); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)

	bus := connect(t, url, log)
	actor := aiv1.Admin{Actor: 9}
	if _, err := ask[aiv1.SettingsSaveRequest, aiv1.SettingsReply](bus, aiv1.SubjAdminSettingsSave, aiv1.SettingsSaveRequest{
		Admin: actor, NewRate: true, Settings: aiv1.Settings{Enabled: true, MarkupBP: 15_000, RateNanoUSDPerTON: 2_000_000_000,
			RateTTLSeconds: 3600, PlatformDayCeilingNanoUSD: 10_000_000_000, RequestsPerMinute: 100}}); err != nil {
		t.Fatal(err)
	}
	m := aiv1.Model{Alias: "fast", Upstream: "nope", Model: "m", InputNanoUSDPerMTok: 1e9, OutputNanoUSDPerMTok: 2e9,
		MaxOutputTokens: 500, Enabled: true}
	save := func() (aiv1.ModelsReply, error) {
		return ask[aiv1.ModelSaveRequest, aiv1.ModelsReply](bus, aiv1.SubjAdminModelSave, aiv1.ModelSaveRequest{Admin: actor, Model: m})
	}
	if _, err := save(); errorsv1.Reason(err) != "unknown_upstream" {
		t.Fatalf("an unconfigured upstream: %v", err)
	}
	m.Upstream = "or"
	if _, err := save(); err != nil {
		t.Fatal(err)
	}
	on, err := ask[aiv1.OwnerSetRequest, aiv1.OwnerSetReply](bus, aiv1.SubjOwnerSet,
		aiv1.OwnerSetRequest{Owner: aiv1.Owner{Instance: "bot-a", User: "user:1"}, Enabled: true})
	if err != nil || on.InstanceKey == "" {
		t.Fatal(err)
	}
	auth := aiv1.InstanceAuth{Instance: "bot-a", InstanceKey: on.InstanceKey}
	req := aiv1.ChatRequest{InstanceAuth: auth, Key: "m1", Model: "fast",
		Messages: []aiv1.Message{{Role: aiv1.RoleUser, Content: "private-question"}}}
	res, err := ask[aiv1.ChatRequest, aiv1.ChatReply](bus, aiv1.SubjChat, req)
	if err != nil || res.Text != "answer-text" || res.PriceNano != 225_000 {
		t.Fatalf("%+v %v", res, err)
	}
	// The next request waits until the first one's charge is recorded.
	bad := req
	bad.InstanceKey, bad.Key = "wrong", "m2"
	if _, err := ask[aiv1.ChatRequest, aiv1.ChatReply](bus, aiv1.SubjChat, bad); errorsv1.Reason(err) != aiv1.ReasonBadInstanceKey {
		t.Fatal(err)
	}
	srv.Stop()
	if err := svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if wallet.Revenue() != 225_000 || wallet.Held() != 0 {
		t.Fatalf("revenue %d held %d", wallet.Revenue(), wallet.Held())
	}
	status, err := ask[aiv1.StatusRequest, aiv1.StatusReply](bus, aiv1.SubjStatus, aiv1.StatusRequest{InstanceAuth: auth})
	if err != nil || !status.On || status.Balance != aiv1.BalanceOK || status.MonthNano != 225_000 ||
		status.Models[0].InputNanoPerMTok != 750_000_000 {
		t.Fatalf("%+v %v", status, err)
	}
	use, err := ask[aiv1.UsageRequest, aiv1.UsageReply](bus, aiv1.SubjAdminUsage, aiv1.UsageRequest{Admin: actor, Days: 1, Limit: 10})
	if err != nil || len(use.Customers) != 1 || use.Customers[0].PriceNano != 225_000 || use.Mismatches != 0 {
		t.Fatalf("%+v %v", use, err)
	}
	for _, secret := range []string{on.InstanceKey, "private-question", "answer-text", "sk-secret"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("%q is in the logs", secret)
		}
	}
}
