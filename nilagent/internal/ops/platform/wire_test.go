package platform_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/products/kit/pgstore/testdb"

	"github.com/mrjvadi/nilagent/internal/manage"
	"github.com/mrjvadi/nilagent/internal/ops/broker"
	"github.com/mrjvadi/nilagent/internal/ops/migrations"
	"github.com/mrjvadi/nilagent/internal/ops/platform"
	"github.com/mrjvadi/nilagent/internal/ops/store"
	"github.com/mrjvadi/nilagent/internal/ops/words"
)

// bus starts a real nats-server; check.sh puts one on PATH.
func bus(t *testing.T) *natsx.Conn {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		bin, err = filepath.Abs("../../../../devstack/deploy-prod/.build/redesign/natsbin/nats-server")
		if _, statErr := os.Stat(bin); err != nil || statErr != nil {
			t.Fatal("no nats-server")
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for range 100 {
		if c, err := natsx.Connect(url, "test", slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
			t.Cleanup(c.Close)
			return c
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not come up")
	return nil
}

func respond[Req, Res any](t *testing.T, c *natsx.Conn, subject string, fn func(Req) Res) {
	t.Helper()
	err := c.QueueRespond(subject, "fake", func(_ context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return nil, err
		}
		return errorsv1.Ok(fn(req)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestARestartOverTheBus(t *testing.T) {
	ctx := context.Background()
	conn := bus(t)
	seen := make(chan string, 8)
	respond(t, conn, creatorv1.SubjInstanceFind, func(r creatorv1.FindRequest) creatorv1.Instance {
		seen <- "find " + r.Username + " " + r.Caller.ServiceID
		return creatorv1.Instance{ID: "inst-1", User: "user:7", Product: "vpn", Version: "0.4.2"}
	})
	respond(t, conn, creatorv1.SubjInstanceRestart, func(r creatorv1.RestartRequest) creatorv1.Instance {
		seen <- "restart " + r.Instance + " " + r.Operator + " " + r.Caller.ServiceKey
		return creatorv1.Instance{ID: r.Instance}
	})
	respond(t, conn, creatorv1.SubjAdminPanelAuditAdd, func(r creatorv1.PanelAuditAddRequest) creatorv1.PanelAccess {
		seen <- "audit " + r.Entry.Actor + " " + r.Entry.Action + " " + string(r.Entry.After)
		return creatorv1.PanelAccess{}
	})

	db := testdb.New(t, testdb.Spec{Product: "nilops", EnvOwner: "NILAGENT_TEST_OWNER_DSN", AppRole: "nilops_app",
		FS: migrations.FS, ProbeTable: "confirmations"})
	st, err := store.Open(ctx, db.AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	said, err := words.New(log)
	if err != nil {
		t.Fatal(err)
	}
	b := &broker.Broker{Owners: []int64{42}, Store: st, Platform: platform.Bus{Conn: conn, Key: "k1"}, Words: said,
		Now: time.Now, Zone: time.UTC, Log: log}
	if err := b.Serve(conn); err != nil {
		t.Fatal(err)
	}

	agent := manage.Client{Conn: conn}
	args := map[string]string{nilopsv1.ArgBot: "shop_bot"}
	res, err := agent.Run(ctx, nilopsv1.RunRequest{Owner: 42, Action: nilopsv1.ActionBotRestart, Args: args})
	if err != nil || res.Confirm == nil {
		t.Fatal(res, err)
	}
	confirm := nilopsv1.ConfirmRequest{Owner: 42, Token: res.Confirm.Token, Action: res.Confirm.Action, Args: res.Confirm.Args, Yes: true}
	if _, err := agent.Confirm(ctx, confirm); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Confirm(ctx, confirm); errorsv1.CodeOf(err) != errorsv1.CodeFailedPrecondition {
		t.Fatal("replay", err)
	}
	for _, want := range []string{"find shop_bot nilops", "restart inst-1 user:42 k1",
		`audit user:42 nil.bot.restart {"by":"Nil","done":true,"for":"user:42"}`} {
		if got := <-seen; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if len(seen) != 0 || strings.Contains(res.Text, "…") {
		t.Error(len(seen), res.Text)
	}
}
