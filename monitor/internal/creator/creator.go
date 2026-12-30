// Package creator asks creator whose bots are whose, and for a check or a
// restart of one. No operation it asks moves money or returns a token.
package creator

import (
	"context"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// wait is how long creator has to answer: a person is waiting, and a missing
// NATS permission shows only as no answer.
const wait = 3 * time.Second

// checkWait is longer than creator's own budget for a check.
const checkWait = 15 * time.Second

// Bot is what the monitor may show about a customer's bot: no price, no
// address, no setting.
type Bot struct {
	ID, Owner         string
	Title, Username   string
	Product, Version  string
	Health            string
	Free              bool
	ExpiresAt         time.Time
	GraceUntil        time.Time
	HasExpiry, Paused bool
}

// Client asks over NATS.
type Client struct {
	Conn   *natsx.Conn
	Caller agentv1.Caller
	names  *nameCache
}

func (c Client) caller() creatorv1.Caller {
	return creatorv1.Caller{ServiceID: c.Caller.ServiceID, ServiceKey: c.Caller.ServiceKey}
}

// Bots returns a person's bots.
func (c Client) Bots(ctx context.Context, user int64) ([]Bot, error) {
	return c.list(ctx, creatorv1.SubjInstances,
		creatorv1.ForUser{Caller: c.caller(), User: "user:" + strconv.FormatInt(user, 10)})
}

// Find returns the bot with this @username, or nothing.
func (c Client) Find(ctx context.Context, username string) ([]Bot, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := natsx.Request[creatorv1.FindRequest, creatorv1.Instance](ctx, c.Conn, creatorv1.SubjInstanceFind,
		creatorv1.FindRequest{Caller: c.caller(), Username: username})
	if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []Bot{view(res)}, nil
}

// EdgeHealth asks what can be wrong with the edge servers now.
func (c Client) EdgeHealth(ctx context.Context) (creatorv1.EdgeHealth, error) {
	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	return natsx.Request[creatorv1.AdminRequest, creatorv1.EdgeHealth](ctx, c.Conn, creatorv1.SubjEdgeHealth,
		creatorv1.AdminRequest{Caller: c.caller()})
}

// Check asks creator what is wrong with one bot.
func (c Client) Check(ctx context.Context, id string) (creatorv1.CheckReply, error) {
	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	return natsx.Request[creatorv1.CheckRequest, creatorv1.CheckReply](ctx, c.Conn, creatorv1.SubjInstanceCheck,
		creatorv1.CheckRequest{Caller: c.caller(), Instance: id})
}

// Restart asks creator to restart one bot, in the name of the person who asked.
func (c Client) Restart(ctx context.Context, id, operator string) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	_, err := natsx.Request[creatorv1.RestartRequest, creatorv1.Instance](ctx, c.Conn, creatorv1.SubjInstanceRestart,
		creatorv1.RestartRequest{Caller: c.caller(), Instance: id, Operator: operator})
	return err
}

func (c Client) list(ctx context.Context, subject string, req any) ([]Bot, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := natsx.Request[any, creatorv1.InstanceList](ctx, c.Conn, subject, req)
	if err != nil {
		return nil, err
	}
	out := make([]Bot, 0, len(res.Items))
	for _, i := range res.Items {
		out = append(out, view(i))
	}
	return out, nil
}

// Bot returns one bot by its id.
func (c Client) Bot(ctx context.Context, id string) (Bot, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	res, err := natsx.Request[creatorv1.InstanceRequest, creatorv1.Instance](ctx, c.Conn, creatorv1.SubjInstance,
		creatorv1.InstanceRequest{Caller: c.caller(), Instance: id})
	if err != nil {
		return Bot{}, err
	}
	return view(res), nil
}

func view(i creatorv1.Instance) Bot {
	return Bot{
		ID: i.ID, Owner: strings.TrimPrefix(i.User, "user:"), Title: i.Title, Username: i.Username,
		Product: i.Product, Version: i.Version, Health: i.Health, Free: i.Free,
		ExpiresAt: i.ExpiresAt, GraceUntil: i.GraceUntil,
	}
}
