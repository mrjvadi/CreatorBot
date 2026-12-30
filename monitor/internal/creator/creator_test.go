package creator_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/testdb"
)

func TestItAsksWithItsOwnIdentityAndKeepsOnlyWhatMayBeShown(t *testing.T) {
	conn, err := natsx.Connect(testdb.NATS(t), "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	bot := creatorv1.Instance{ID: "inst:a", User: "user:500", Username: "shop", AdminURL: "http://secret", Health: "healthy",
		ExpiresAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	var asked creatorv1.ForUser
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(conn.QueueRespond(creatorv1.SubjInstances, "q", func(_ context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[creatorv1.ForUser](body)
		asked = req
		return errorsv1.Ok(creatorv1.InstanceList{Items: []creatorv1.Instance{bot}}), err
	}))
	must(conn.QueueRespond(creatorv1.SubjInstance, "q", func(context.Context, []byte) (any, error) {
		return errorsv1.Ok(bot), nil
	}))
	c := creator.Client{Conn: conn, Caller: agentv1.Caller{ServiceID: "monitor", ServiceKey: "k"}}
	ctx := context.Background()
	got, err := c.Bots(ctx, 500)
	must(err)
	if len(got) != 1 || got[0].Owner != "500" || got[0].Username != "shop" || asked.User != "user:500" || asked.Caller.ServiceID != "monitor" {
		t.Fatalf("%+v %+v", got, asked)
	}
	must(asked.Validate())
	one, err := c.Bot(ctx, "inst:a")
	must(err)
	if one != got[0] {
		t.Fatalf("%+v", one)
	}
	// Nobody serves the search: it fails quickly instead of hanging the chat.
	start := time.Now()
	if _, err := c.Find(ctx, "shop"); err == nil || time.Since(start) > 5*time.Second {
		t.Fatal(err, time.Since(start))
	}

	var restart creatorv1.RestartRequest
	must(conn.QueueRespond(creatorv1.SubjInstanceFind, "q", func(context.Context, []byte) (any, error) {
		return errorsv1.Fail[creatorv1.Instance](errorsv1.New(errorsv1.CodeNotFound, "no")), nil
	}))
	must(conn.QueueRespond(creatorv1.SubjInstanceRestart, "q", func(_ context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[creatorv1.RestartRequest](body)
		restart = req
		return errorsv1.Ok(bot), err
	}))
	must(conn.QueueRespond(creatorv1.SubjInstanceCheck, "q", func(context.Context, []byte) (any, error) {
		return errorsv1.Ok(creatorv1.CheckReply{Instance: "inst:a"}), nil
	}))
	if found, err := c.Find(ctx, "nobody"); err != nil || len(found) != 0 {
		t.Fatalf("an unknown name: %v %v", found, err)
	}
	rep, err := c.Check(ctx, "inst:a")
	must(err)
	must(c.Restart(ctx, "inst:a", "tg:11"))
	if rep.Instance != "inst:a" || restart.Instance != "inst:a" || restart.Operator != "tg:11" || restart.Caller.ServiceID != "monitor" {
		t.Fatalf("%+v %+v", rep, restart)
	}
}
