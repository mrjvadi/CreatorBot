package lookup

import (
	"context"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// What edged asks creator about the edge servers.

// Nodes is which edges to dial; mainKey is edged's public tunnel key.
func (n *NATS) Nodes(ctx context.Context, mainKey string) (creatorv1.EdgeNodes, error) {
	if n.Secret == "" {
		return creatorv1.EdgeNodes{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, n.timeout())
	defer cancel()
	return natsx.Request[creatorv1.EdgeNodesRequest, creatorv1.EdgeNodes](ctx, n.Conn, creatorv1.SubjEdgeNodes,
		creatorv1.EdgeNodesRequest{Caller: n.caller(), MainKey: mainKey})
}

// Report tells creator what edged saw of the edges.
func (n *NATS) Report(ctx context.Context, r creatorv1.EdgeReport) error {
	if n.Secret == "" {
		return ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, max(n.timeout(), 5*time.Second))
	defer cancel()
	r.Caller = n.caller()
	_, err := natsx.Request[creatorv1.EdgeReport, creatorv1.EdgeReported](ctx, n.Conn, creatorv1.SubjEdgeReport,
		r)
	return err
}

// Watch calls changed when creator says the edge servers changed.
func (n *NATS) Watch(changed func()) error {
	return n.Conn.QueueRespond(creatorv1.EvtEdgesChanged, "edge", func(context.Context, []byte) (any, error) {
		changed()
		return nil, nil
	})
}

// Stay passes on an instance's choice to keep its address.
func (n *NATS) Stay(ctx context.Context, instance string, stay bool) error {
	if n.Secret == "" {
		return ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, n.timeout())
	defer cancel()
	_, err := natsx.Request[creatorv1.EdgeStayRequest, creatorv1.EdgeReported](ctx, n.Conn, creatorv1.SubjEdgeStay,
		creatorv1.EdgeStayRequest{Caller: n.caller(), Instance: instance, Stay: stay})
	return err
}
