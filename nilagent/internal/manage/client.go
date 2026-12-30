package manage

import (
	"context"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Broker is nilopsd as the bot sees it.
type Broker interface {
	Run(ctx context.Context, r nilopsv1.RunRequest) (nilopsv1.Reply, error)
	Confirm(ctx context.Context, r nilopsv1.ConfirmRequest) (nilopsv1.Reply, error)
}

// Client asks nilopsd over the bus, the only subjects the agent's role has.
type Client struct{ Conn *natsx.Conn }

// Run implements Broker.
func (c Client) Run(ctx context.Context, r nilopsv1.RunRequest) (nilopsv1.Reply, error) {
	return natsx.Request[nilopsv1.RunRequest, nilopsv1.Reply](ctx, c.Conn, nilopsv1.SubjRun, r)
}

// Confirm implements Broker.
func (c Client) Confirm(ctx context.Context, r nilopsv1.ConfirmRequest) (nilopsv1.Reply, error) {
	return natsx.Request[nilopsv1.ConfirmRequest, nilopsv1.Reply](ctx, c.Conn, nilopsv1.SubjConfirm, r)
}
