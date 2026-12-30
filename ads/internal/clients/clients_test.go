package clients_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/ads/internal/clients"
)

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
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return fmt.Sprintf("nats://127.0.0.1:%d", port)
}

// A member-bot that does not know NotBefore answers from its cache: ads must
// not take an answer older than the moment the chat was seen again.
func TestAnAnswerFromBeforeTheReturnIsRefused(t *testing.T) {
	url := broker(t)
	connect := func() *natsx.Conn {
		var err error
		for range 100 {
			var c *natsx.Conn
			if c, err = natsx.Connect(url, "test", slog.New(slog.DiscardHandler)); err == nil {
				t.Cleanup(c.Close)
				return c
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(err)
		return nil
	}
	returned := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	var checked time.Time
	var asked memberv1.CheckRequest
	if err := connect().QueueRespond(memberv1.SubjCheck, memberv1.SubjQueue, func(_ context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[memberv1.CheckRequest](body)
		asked = req
		return errorsv1.Ok(memberv1.CheckReply{Member: true, Status: memberv1.StatusMember, CheckedAt: checked}), err
	}); err != nil {
		t.Fatal(err)
	}
	cl, err := clients.New(connect(), "ads", "key")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	checked = returned.Add(-time.Hour)
	if _, err := cl.IsMemberSince(ctx, -1, 7, returned); err == nil {
		t.Fatal("a cached answer from before the gap was taken")
	}
	if asked.NotBefore == nil || !asked.NotBefore.Equal(returned) {
		t.Fatalf("asked %+v", asked)
	}
	// Without a floor any age will do; a fresh answer passes the floor.
	if in, err := cl.IsMember(ctx, -1, 7); err != nil || !in {
		t.Fatal(in, err)
	}
	checked = returned.Add(time.Second)
	if in, err := cl.IsMemberSince(ctx, -1, 7, returned); err != nil || !in {
		t.Fatal(in, err)
	}
}
