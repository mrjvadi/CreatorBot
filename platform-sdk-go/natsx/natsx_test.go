package natsx_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// These tests run against a real nats-server, because what is being tested is
// what the transport does when the broker behaves in ways a fake never would:
// nobody subscribed, a responder that never answers, a reply that does not
// decode. A mock would return whatever it was told to.
//
// Set NATS_SERVER_BIN if nats-server is not on PATH; without it they skip.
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
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if nc, err := nats.Connect(url); err == nil {
			nc.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not come up")
	return ""
}

func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func dial(t *testing.T, url string, opts ...natsx.Option) *natsx.Conn {
	t.Helper()
	c, err := natsx.Connect(url, "test", quiet(), opts...)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

type echoReq struct {
	Say string `json:"say"`
}
type echoRes struct {
	Heard string `json:"heard"`
}

// ── the happy path ─────────────────────────────────────────────────────────

func TestAResultComesBackDecoded(t *testing.T) {
	url := broker(t)
	server := dial(t, url)
	client := dial(t, url)

	if err := server.QueueRespond("svc.v1.test.echo", "workers",
		func(_ context.Context, body []byte) (any, error) {
			req, err := natsx.Decode[echoReq](body)
			if err != nil {
				return errorsv1.Fail[echoRes](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed")), nil
			}
			return errorsv1.Ok(echoRes{Heard: req.Say}), nil
		}); err != nil {
		t.Fatal(err)
	}

	res, err := natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.echo", echoReq{Say: "hello"})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if res.Heard != "hello" {
		t.Fatalf("heard %q", res.Heard)
	}
}

func TestAQueueGroupAnswersOnce(t *testing.T) {
	// Several instances share the load and each request is answered once.
	url := broker(t)
	client := dial(t, url)

	var answered atomic.Int64
	for range 3 {
		c := dial(t, url)
		if err := c.QueueRespond("svc.v1.test.count", "workers",
			func(_ context.Context, _ []byte) (any, error) {
				answered.Add(1)
				return errorsv1.Ok(echoRes{Heard: "ok"}), nil
			}); err != nil {
			t.Fatal(err)
		}
	}

	for range 5 {
		if _, err := natsx.Request[echoReq, echoRes](context.Background(), client,
			"svc.v1.test.count", echoReq{}); err != nil {
			t.Fatal(err)
		}
	}
	if got := answered.Load(); got != 5 {
		t.Fatalf("5 requests were answered %d times", got)
	}
}

// ── a refusal survives the wire intact ─────────────────────────────────────

func TestACodeAndReasonSurviveTheWire(t *testing.T) {
	// This is the whole point of the envelope. A caller has to be able to tell
	// "insufficient funds" from "the service is broken" without reading text.
	url := broker(t)
	server := dial(t, url)
	client := dial(t, url)

	if err := server.QueueRespond("svc.v1.test.refuse", "workers",
		func(_ context.Context, _ []byte) (any, error) {
			return errorsv1.Fail[echoRes](
				errorsv1.New(errorsv1.CodeFailedPrecondition, "balance is below the price").
					WithReason("insufficient_funds")), nil
		}); err != nil {
		t.Fatal(err)
	}

	_, err := natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.refuse", echoReq{})
	if err == nil {
		t.Fatal("a refusal must come back as an error")
	}
	if got := errorsv1.CodeOf(err); got != errorsv1.CodeFailedPrecondition {
		t.Errorf("code came back as %q", got)
	}
	if got := errorsv1.Reason(err); got != "insufficient_funds" {
		t.Errorf("reason came back as %q", got)
	}
	if errorsv1.IsRetryable(err) {
		t.Error("a precondition failure must not be marked retryable")
	}
}

// ── the two transport failures that are not the same failure ───────────────

func TestNobodyListeningIsRetryable(t *testing.T) {
	// Nobody was subscribed, so the request certainly did not arrive. Retrying
	// is safe whether or not the operation is idempotent.
	url := broker(t)
	client := dial(t, url)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := natsx.Request[echoReq, echoRes](ctx, client, "svc.v1.test.nobody", echoReq{})
	if err == nil {
		t.Fatal("a request nobody serves must fail")
	}
	if got := errorsv1.CodeOf(err); got != errorsv1.CodeUnavailable {
		t.Fatalf("code came back as %q, want unavailable", got)
	}
	if !errorsv1.IsRetryable(err) {
		t.Error("a request that certainly did not arrive is safe to retry")
	}
}

func TestATimeoutIsNotMarkedRetryable(t *testing.T) {
	// The request may well have arrived and been carried out; the answer is
	// what went missing. Only the caller knows whether replaying it is safe,
	// so the transport must not decide for them.
	url := broker(t)
	server := dial(t, url)
	client := dial(t, url, natsx.WithTimeout(300*time.Millisecond))

	if err := server.QueueRespond("svc.v1.test.silent", "workers",
		func(ctx context.Context, _ []byte) (any, error) {
			<-ctx.Done() // never answers in time
			return nil, ctx.Err()
		}); err != nil {
		t.Fatal(err)
	}

	_, err := natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.silent", echoReq{})
	if err == nil {
		t.Fatal("a request nobody answers must fail")
	}
	if got := errorsv1.CodeOf(err); got != errorsv1.CodeDeadlineExceeded {
		t.Fatalf("code came back as %q, want deadline_exceeded", got)
	}
	if errorsv1.IsRetryable(err) {
		t.Fatal("a timed-out call must not be retried automatically: it may already have landed")
	}
	// And the two are genuinely different, which is the point.
	if errorsv1.CodeDeadlineExceeded == errorsv1.CodeUnavailable {
		t.Fatal("premise wrong")
	}
}

func TestACallerDeadlineIsHonouredOverTheDefault(t *testing.T) {
	url := broker(t)
	server := dial(t, url)
	client := dial(t, url, natsx.WithTimeout(time.Hour))

	if err := server.QueueRespond("svc.v1.test.slow", "workers",
		func(ctx context.Context, _ []byte) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := natsx.Request[echoReq, echoRes](ctx, client, "svc.v1.test.slow", echoReq{}); err == nil {
		t.Fatal("expected a deadline")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the caller's deadline was ignored: waited %v", elapsed)
	}
}

// ── replies that are not what the contract describes ───────────────────────

func TestAnUndecodableReplyIsNotAnEmptySuccess(t *testing.T) {
	// Handing back a zero value here is how a caller ends up acting on a
	// balance of nothing, or a purchase with no id.
	url := broker(t)
	client := dial(t, url)

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	if _, err := nc.Subscribe("svc.v1.test.garbage", func(msg *nats.Msg) {
		_ = msg.Respond([]byte("this is not json"))
	}); err != nil {
		t.Fatal(err)
	}
	// The request goes out on another connection; until this one's
	// subscription reaches the server, it can arrive to no responders.
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}

	_, err = natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.garbage", echoReq{})
	if err == nil {
		t.Fatal("a reply that cannot be decoded must be an error")
	}
	if got := errorsv1.CodeOf(err); got != errorsv1.CodeInternal {
		t.Errorf("code came back as %q", got)
	}
}

func TestAnEmptyEnvelopeIsAnError(t *testing.T) {
	url := broker(t)
	client := dial(t, url)

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	if _, err := nc.Subscribe("svc.v1.test.empty", func(msg *nats.Msg) {
		_ = msg.Respond([]byte(`{}`))
	}); err != nil {
		t.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}

	if _, err := natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.empty", echoReq{}); err == nil {
		t.Fatal("an envelope carrying neither a result nor an error must not unpack as success")
	}
}

// ── a handler that fails still answers ─────────────────────────────────────

func TestAFailingHandlerStillReplies(t *testing.T) {
	// A caller waiting on request-reply would otherwise sit until its timeout,
	// turning a clear failure into an ambiguous one.
	url := broker(t)
	server := dial(t, url)
	client := dial(t, url, natsx.WithTimeout(3*time.Second))

	if err := server.QueueRespond("svc.v1.test.boom", "workers",
		func(_ context.Context, _ []byte) (any, error) {
			return nil, errors.New("the database is on fire")
		}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err := natsx.Request[echoReq, echoRes](context.Background(), client,
		"svc.v1.test.boom", echoReq{})
	if err == nil {
		t.Fatal("a failed handler must produce an error at the caller")
	}
	if got := errorsv1.CodeOf(err); got != errorsv1.CodeInternal {
		t.Errorf("code came back as %q", got)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the caller waited %v — the failure was not answered", elapsed)
	}
	// And the detail stayed on the server: whoever asked is not told which
	// component failed.
	if msg := err.Error(); contains(msg, "database") || contains(msg, "fire") {
		t.Errorf("the internal detail leaked to the caller: %q", msg)
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		(func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		})()
}
