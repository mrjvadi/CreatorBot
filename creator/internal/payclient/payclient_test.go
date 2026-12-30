package payclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/purchase"
)

// These run against a real nats-server and a stub that answers in the wallet's
// own contract shapes. The stub is not a mock of the client — it is the other
// end of the wire, so what is tested is the thing that actually breaks between
// two services: the encoding, and what a refusal turns into on arrival.
func broker(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not on PATH")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start nats-server: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := natsx.Connect(url, "probe", quiet())
		if err == nil {
			c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not come up")
	return ""
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func dial(t *testing.T, url string, opts ...natsx.Option) *natsx.Conn {
	t.Helper()
	c, err := natsx.Connect(url, "test", quiet(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// stubWallet answers the hold subjects. `seen` records the last request of each
// kind so a test can check what actually went over the wire.
type stubWallet struct {
	holds    []walletv1.HoldRequest
	captures []walletv1.CaptureRequest
	releases []walletv1.ReleaseRequest

	// answer, when set, replaces the default success reply.
	answer *errorsv1.Error
}

func (w *stubWallet) serve(t *testing.T, conn *natsx.Conn) {
	t.Helper()
	reply := func() any {
		if w.answer != nil {
			return errorsv1.Fail[walletv1.HoldReply](w.answer)
		}
		return errorsv1.Ok(walletv1.HoldReply{HoldID: "h", State: walletv1.HoldHeld})
	}

	register := func(subject string, record func([]byte) error) {
		if err := conn.QueueRespond(subject, walletv1.SubjQueue,
			func(_ context.Context, body []byte) (any, error) {
				if err := record(body); err != nil {
					return errorsv1.Fail[walletv1.HoldReply](
						errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
				}
				return reply(), nil
			}); err != nil {
			t.Fatal(err)
		}
	}

	register(walletv1.SubjHold, func(b []byte) error {
		r, err := natsx.Decode[walletv1.HoldRequest](b)
		if err != nil {
			return err
		}
		w.holds = append(w.holds, r)
		return r.Validate()
	})
	register(walletv1.SubjCapture, func(b []byte) error {
		r, err := natsx.Decode[walletv1.CaptureRequest](b)
		if err != nil {
			return err
		}
		w.captures = append(w.captures, r)
		return r.Validate()
	})
	register(walletv1.SubjRelease, func(b []byte) error {
		r, err := natsx.Decode[walletv1.ReleaseRequest](b)
		if err != nil {
			return err
		}
		w.releases = append(w.releases, r)
		return r.Validate()
	})
}

func client(t *testing.T, url string, opts ...natsx.Option) (*payclient.Client, *stubWallet) {
	t.Helper()
	w := &stubWallet{}
	w.serve(t, dial(t, url))
	c, err := payclient.New(dial(t, url, opts...), "creator", "a-service-key")
	if err != nil {
		t.Fatal(err)
	}
	return c, w
}

func ton(minor int64) moneyv1.Positive {
	return moneyv1.MustPositive(moneyv1.AssetTON, minor)
}

// sellableOffer is the least catalog a purchase can be made from.
func sellableOffer(t *testing.T) catalog.Offer {
	t.Helper()
	o := catalog.Offer{
		Product: catalog.Product{ID: "prod_1", Slug: "echo", Title: "Echo", CreatedAt: time.Now()},
		Version: catalog.ProductVersion{
			ID: "ver_1", Product: "prod_1", Version: "1.0.0",
			ArtifactRef: "registry/echo@sha256:abc", Released: true, CreatedAt: time.Now(),
		},
		Plan: catalog.Plan{
			ID: "plan_1", Product: "prod_1", Version: "ver_1", Title: "Pro",
			Price: ton(5_000_000_000), Term: catalog.Term{Days: 30}, CreatedAt: time.Now(),
		},
	}
	if err := o.Sellable(); err != nil {
		t.Fatalf("the test offer is not sellable: %v", err)
	}
	return o
}

// ── what goes over the wire ────────────────────────────────────────────────

func TestAHoldCarriesTheKeyAndTheHoldID(t *testing.T) {
	// Both are derived from the purchase id, and both have to arrive: the key
	// is what makes a retry replay instead of charging twice, and the hold id
	// is what makes a resumed saga address the same reservation instead of
	// opening a second one.
	url := broker(t)
	c, w := client(t, url)

	p, err := purchase.New("buy_1", "user_7", sellableOffer(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PlaceHold(context.Background(), p.HoldKey(), p.HoldID(), string(p.User), ton(5_000_000_000)); err != nil {
		t.Fatalf("hold: %v", err)
	}

	if len(w.holds) != 1 {
		t.Fatalf("the wallet saw %d holds", len(w.holds))
	}
	got := w.holds[0]
	if got.IdempotencyKey != "purchase:buy_1:hold" {
		t.Errorf("key arrived as %q", got.IdempotencyKey)
	}
	if got.HoldID != "purchase:buy_1" {
		t.Errorf("hold id arrived as %q", got.HoldID)
	}
	if got.Party.Kind != walletv1.PartyUser || got.Party.ID != "user_7" {
		t.Errorf("party arrived as %s", got.Party)
	}
	if got.Amount.Minor() != 5_000_000_000 || got.Amount.Asset() != moneyv1.AssetTON {
		t.Errorf("amount arrived as %d %s", got.Amount.Minor(), got.Amount.Asset())
	}
	if got.Caller.ServiceID != "creator" || got.Caller.ServiceKey == "" {
		t.Errorf("caller arrived as %+v", got.Caller)
	}
}

func TestTheSameRetrySendsTheIdenticalRequest(t *testing.T) {
	// The whole protection against a double charge is that a resumed step
	// sends a byte-identical request, so the wallet replays. If anything in
	// here were generated per attempt, that would silently stop working.
	url := broker(t)
	c, w := client(t, url)

	p, err := purchase.New("buy_1", "user_7", sellableOffer(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := c.PlaceHold(context.Background(), p.HoldKey(), p.HoldID(),
			string(p.User), ton(5_000_000_000)); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.holds) != 3 {
		t.Fatalf("expected 3 requests, saw %d", len(w.holds))
	}
	for i, h := range w.holds[1:] {
		if h != w.holds[0] {
			t.Fatalf("attempt %d differed from the first: %+v vs %+v", i+2, h, w.holds[0])
		}
	}
}

func TestCaptureAndReleaseUseTheirOwnKeys(t *testing.T) {
	// Three steps, three keys. Sharing one would make the wallet replay the
	// hold's answer when asked to capture.
	url := broker(t)
	c, w := client(t, url)

	p, err := purchase.New("buy_1", "user_7", sellableOffer(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Capture(context.Background(), p.CaptureKey(), p.HoldID(),
		"system:creator-revenue", ton(5_000_000_000)); err != nil {
		t.Fatal(err)
	}
	if err := c.Release(context.Background(), p.ReleaseKey(), p.HoldID()); err != nil {
		t.Fatal(err)
	}

	if got := w.captures[0].IdempotencyKey; got != p.CaptureKey() {
		t.Errorf("capture key arrived as %q", got)
	}
	if got := w.releases[0].IdempotencyKey; got != p.ReleaseKey() {
		t.Errorf("release key arrived as %q", got)
	}
	keys := map[string]bool{p.HoldKey(): true, p.CaptureKey(): true, p.ReleaseKey(): true}
	if len(keys) != 3 {
		t.Fatalf("the three steps did not use three distinct keys: %v", keys)
	}
	// Both settle the same reservation, though.
	if w.captures[0].HoldID != p.HoldID() || w.releases[0].HoldID != p.HoldID() {
		t.Error("capture and release must address the hold that was placed")
	}
	if w.captures[0].Destination.Kind != walletv1.PartySystem {
		t.Errorf("capture went to %s", w.captures[0].Destination)
	}
}

// ── naming a party ─────────────────────────────────────────────────────────

func TestABareStringIsAUser(t *testing.T) {
	p, err := payclient.Party("12345")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != walletv1.PartyUser || p.ID != "12345" {
		t.Fatalf("got %s", p)
	}
}

func TestAnUnknownKindIsRefusedNotGuessed(t *testing.T) {
	// A capture sent to a party the wallet reads differently than creator
	// meant is money going somewhere nobody chose.
	for _, bad := range []string{"", "admin:7", "user:", ":7"} {
		if _, err := payclient.Party(bad); err == nil {
			t.Errorf("party %q must be refused", bad)
		}
	}
	for _, good := range []string{"user:7", "system:creator-revenue", "external:ton-bridge"} {
		if _, err := payclient.Party(good); err != nil {
			t.Errorf("party %q should be fine: %v", good, err)
		}
	}
}

// ── refusals ───────────────────────────────────────────────────────────────

func TestInsufficientFundsIsCreatorsOwnError(t *testing.T) {
	// A buyer who cannot cover a price is a normal outcome of asking to buy.
	// The saga turns it into a refused purchase, which it can only do if it
	// can tell this apart from a wallet that is broken.
	url := broker(t)
	c, w := client(t, url)
	w.answer = errorsv1.New(errorsv1.CodeFailedPrecondition,
		"balance 3000000000 TON is below the price of 5000000000 TON").
		WithReason(walletv1.ReasonInsufficientFunds)

	err := c.PlaceHold(context.Background(), "k", "h", "user_7", ton(5_000_000_000))
	if !errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatalf("got %v, want creator's insufficient-funds error", err)
	}
	if payclient.Retryable(err) {
		t.Error("retrying will not change the balance")
	}
}

func TestARefusalThatSharesACodeIsStillToldApart(t *testing.T) {
	// Insufficient funds and a hold that was already settled are both
	// CodeFailedPrecondition, and the saga must do completely different things
	// about them. Only the reason separates them.
	url := broker(t)
	c, w := client(t, url)
	w.answer = errorsv1.New(errorsv1.CodeFailedPrecondition,
		"hold purchase:buy_1 was already captured").
		WithReason(walletv1.ReasonHoldSettled)

	err := c.Release(context.Background(), "k", "purchase:buy_1")
	if !errors.Is(err, payclient.ErrHoldSettled) {
		t.Fatalf("got %v, want a settled-hold error", err)
	}
	if errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatal("a settled hold is not a funding problem")
	}
}

func TestAMissingHoldIsItsOwnError(t *testing.T) {
	url := broker(t)
	c, w := client(t, url)
	w.answer = errorsv1.New(errorsv1.CodeNotFound, "no such hold").
		WithReason(walletv1.ReasonHoldNotFound)

	err := c.Release(context.Background(), "k", "purchase:missing")
	if !errors.Is(err, payclient.ErrHoldNotFound) {
		t.Fatalf("got %v", err)
	}
	if payclient.Retryable(err) {
		t.Error("a hold that does not exist will not appear on a retry")
	}
}

func TestAnUnexpectedRefusalPassesThroughRatherThanBeingGuessedAt(t *testing.T) {
	// A reason this client does not know about must not be quietly folded into
	// one it does. The saga seeing an error it does not understand is correct;
	// the saga refusing a purchase because of a misread error is not.
	url := broker(t)
	c, w := client(t, url)
	w.answer = errorsv1.New(errorsv1.CodeFailedPrecondition, "something new").
		WithReason("some_future_reason")

	err := c.PlaceHold(context.Background(), "k", "h", "user_7", ton(1))
	if err == nil {
		t.Fatal("expected an error")
	}
	if errors.Is(err, purchase.ErrInsufficientFunds) || errors.Is(err, payclient.ErrHoldSettled) {
		t.Fatalf("an unknown reason was folded into a known one: %v", err)
	}
}

// ── the wallet being unreachable is not the buyer's problem ────────────────

func TestAWalletNobodyIsServingIsRetryable(t *testing.T) {
	url := broker(t)
	c, err := payclient.New(dial(t, url, natsx.WithTimeout(time.Second)), "creator", "key")
	if err != nil {
		t.Fatal(err)
	}

	err = c.PlaceHold(context.Background(), "k", "h", "user_7", ton(1))
	if err == nil {
		t.Fatal("expected a failure")
	}
	if errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatal("a wallet that is down must never look like a buyer who is broke")
	}
	if !payclient.Retryable(err) {
		t.Fatalf("a request nobody received should be retried: %v", err)
	}
}

func TestATimeoutIsRetryableBecauseTheKeysAreDerived(t *testing.T) {
	// The call may well have landed. Resending is safe only because every
	// command carries a key derived from the purchase id, so the wallet
	// replays rather than repeating — which is creator's knowledge about its
	// own keys, and why this decision lives here and not in the transport.
	url := broker(t)
	stub := dial(t, url)
	if err := stub.QueueRespond(walletv1.SubjHold, walletv1.SubjQueue,
		func(ctx context.Context, _ []byte) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}); err != nil {
		t.Fatal(err)
	}
	c, err := payclient.New(dial(t, url, natsx.WithTimeout(300*time.Millisecond)), "creator", "key")
	if err != nil {
		t.Fatal(err)
	}

	err = c.PlaceHold(context.Background(), "k", "h", "user_7", ton(1))
	if err == nil {
		t.Fatal("expected a timeout")
	}
	if !payclient.Retryable(err) {
		t.Fatalf("a timed-out command with a derived key is safe to resend: %v", err)
	}
	if errors.Is(err, purchase.ErrInsufficientFunds) {
		t.Fatal("a timeout is not a funding problem")
	}
}

// ── things that never reach the wire ───────────────────────────────────────

func TestAClientWithNoServiceKeyIsRefusedAtStartup(t *testing.T) {
	// NATS has no per-subject authorization here, so this key is the only
	// thing standing between a client and the ability to move balances. A
	// client that discovered it was missing at the first payment would be
	// finding out at the worst possible moment.
	url := broker(t)
	conn := dial(t, url)

	if _, err := payclient.New(conn, "creator", ""); err == nil {
		t.Error("a client with no service key must not start")
	}
	if _, err := payclient.New(conn, "", "key"); err == nil {
		t.Error("a client with no service id must not start")
	}
	if _, err := payclient.New(nil, "creator", "key"); err == nil {
		t.Error("a client with no connection must not start")
	}
}

func TestAZeroAmountNeverLeavesTheProcess(t *testing.T) {
	url := broker(t)
	c, w := client(t, url)

	if err := c.PlaceHold(context.Background(), "k", "h", "user_7", moneyv1.Positive{}); err == nil {
		t.Fatal("an amount of nothing must be refused")
	}
	if len(w.holds) != 0 {
		t.Fatal("a request the contract already refuses should not cost a round trip")
	}
}

func TestAHoldWithNoKeyIsRefusedBeforeSending(t *testing.T) {
	url := broker(t)
	c, w := client(t, url)

	if err := c.PlaceHold(context.Background(), "", "h", "user_7", ton(1)); err == nil {
		t.Fatal("a command with no idempotency key must be refused")
	}
	if len(w.holds) != 0 {
		t.Fatal("it should not have been sent")
	}
}
