package main

import (
	"context"
	"log/slog"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/edges"
	"github.com/mrjvadi/creator/internal/outgoing"
	"github.com/mrjvadi/creator/internal/store"
)

// newEdges builds the edge server registry. The environment's domain settings
// only fill it the first time.
func newEdges(ctx context.Context, st *store.Store, cfg config, conn *natsx.Conn, out *outgoing.Service, now func() time.Time, log *slog.Logger) (*edges.Service, error) {
	svc, err := edges.New(st, edges.Config{
		Outgoing: out,
		Seed: edges.Settings{
			BaseDomain: cfg.BotsDomain, DomainsOn: cfg.BotsDomain != "", Image: cfg.EdgeImage, ACMEEmail: cfg.ACMEEmail,
		},
		EdgeTarget: cfg.EdgeTarget, EdgeIPs: cfg.EdgeIPs, PanelDomain: cfg.PanelDomain,
		Resolvers: domains.NewNetResolvers(cfg.DNSResolvers), Now: now,
		Changed: func() {
			if err := conn.Publish(context.Background(), creatorv1.EvtEdgesChanged, struct{}{}); err != nil {
				log.Warn("edged not told of the change; it asks again on its own", "err", err)
			}
		},
	}, log)
	if err != nil {
		return nil, err
	}
	return svc, svc.Load(ctx)
}

// newOutgoing builds what sends bots' requests out through the edges.
func newOutgoing(st *store.Store, cfg config, agents outgoing.Agents, now func() time.Time, log *slog.Logger) (*outgoing.Service, error) {
	return outgoing.New(st, agents, outgoing.Config{
		Key: cfg.OutgoingKey, ProxyURL: cfg.OutgoingProxyURL, TelegramURL: cfg.TelegramProxyURL,
		Products: cfg.OutgoingProducts, MinVersion: cfg.OutgoingMinVersion,
		PublicURL: domains.PublicURL, Now: now,
	}, log)
}
