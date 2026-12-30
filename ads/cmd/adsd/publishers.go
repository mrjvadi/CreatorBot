package main

import (
	"context"
	"log/slog"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/ads/internal/service"
)

// How often waiting join links are made (one per chat per pass) and the
// made ones checked and tidied.
const (
	linkEvery     = 3 * time.Second
	maintainEvery = time.Minute
)

// route is one subject and its handler.
type route struct {
	subject string
	handler natsx.Handler
}

// subscribePublisherEvents listens for what the publishers' bots report.
// Joins and leaves are money and the member-bot keeps each until it is
// confirmed here; the rest are best effort, repaired by the next sample.
func subscribePublisherEvents(conn *natsx.Conn, svc *service.Service, log *slog.Logger) error {
	for _, r := range []route{
		{publisherv1.SubjChatSeen, event(log, svc.ChatSeen)},
		{publisherv1.SubjChatMembers, event(log, svc.ChatMembers)},
		{publisherv1.SubjPostDone, event(log, svc.PostDone)},
		{publisherv1.SubjJoin, confirmed(log, svc.Join)},
		{publisherv1.SubjGroupActivity, event(log, svc.GroupActivity)},
		{publisherv1.SubjAskAnswer, event(log, svc.AskAnswer)},
	} {
		if err := conn.QueueRespond(r.subject, adsv1.SubjQueue, r.handler); err != nil {
			return err
		}
	}
	return nil
}

// publisherRoutes are the operator's and chat owners' subjects for
// publishers and verification.
func publisherRoutes(svc *service.Service) []route {
	return []route{
		{adsv1.SubjPublisherChats, handle(svc.PublisherChats)},
		{adsv1.SubjPublisherChat, handle(svc.PublisherChat)},
		{adsv1.SubjPublisherDecide, handle(svc.PublisherDecide)},
		{adsv1.SubjPublisherUpdate, handle(svc.PublisherUpdate)},
		{adsv1.SubjGroupTiers, handle(svc.GroupTiers)},
		{adsv1.SubjSaveGroupTiers, handle(svc.SaveGroupTiers)},
		{adsv1.SubjBan, handle(svc.Ban)},
		{adsv1.SubjUnban, handle(svc.Unban)},
		{adsv1.SubjBans, handle(svc.Bans)},
		{adsv1.SubjVerifySource, handle(svc.VerifySource)},
		{adsv1.SubjVerifyUser, handle(svc.VerifyUser)},
		{adsv1.SubjAudit, handle(svc.Audit)},
		{adsv1.SubjMyChats, handle(svc.MyChats)},
		{adsv1.SubjMyChatUpdate, handle(svc.MyChatUpdate)},
		{adsv1.SubjMyEarnings, handle(svc.MyEarnings)},
	}
}

// startPublisherLoops runs the scheduler (posts and takedowns) and the daily
// verification of every source (which scores a source once a day whatever the
// pass interval).
func startPublisherLoops(ctx context.Context, svc *service.Service, cfg config, log *slog.Logger) {
	go every(ctx, cfg.PublishEvery, func() { svc.PublishTick(ctx) })
	// Join links are made ahead of the products' requests, never inside one.
	go every(ctx, linkEvery, func() { svc.MakeLinks(ctx) })
	go every(ctx, linkEvery, func() { svc.RecheckGaps(ctx) })
	go every(ctx, maintainEvery, func() { svc.MaintainLinks(ctx) })
	go every(ctx, cfg.ScoreEvery, func() {
		if err := svc.ScoreSources(ctx); err != nil {
			log.Error("score sources", "err", err)
		}
	})
}

// every runs fn now and then at each interval until ctx ends.
func every(ctx context.Context, d time.Duration, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		fn()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// event turns a typed event handler into a transport handler: a malformed or
// refused event is logged and dropped, never replied to as an error (the bots
// publish and move on).
func event[Ev any](log *slog.Logger, fn func(context.Context, Ev) error) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		e, err := natsx.Decode[Ev](body)
		if err != nil {
			log.Warn("malformed publisher event", "err", err)
			return nil, nil //nolint:nilerr // a bad event is dropped, not answered
		}
		if err := fn(ctx, e); err != nil {
			log.Warn("publisher event not applied", "err", err)
		}
		return nil, nil
	}
}

// confirmed answers the sender once the event is stored, so that it can stop
// keeping it. An event that can never apply is answered the same way; any
// other failure asks for it again. A sender that only publishes hears nothing.
func confirmed[Ev any](log *slog.Logger, fn func(context.Context, Ev) error) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		e, err := natsx.Decode[Ev](body)
		if err == nil {
			err = fn(ctx, e)
			if err != nil && !service.Permanent(err) {
				log.Error("event not stored, the sender will try again", "err", err)
				return errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodeUnavailable, "not stored").WithRetryable(true)), nil
			}
		}
		if err != nil {
			log.Warn("event refused for good", "err", err)
		}
		return errorsv1.Ok(struct{}{}), nil
	}
}
