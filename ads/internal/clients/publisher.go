package clients

import (
	"context"
	"fmt"
	"time"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Publisher is how the ads service reaches the bots that sit in publishers'
// chats (the pool member-bot for channels, the group watcher for groups) and
// the member-bot that makes invite links in the advertiser's channel. Every
// call is a request; a failure is an error the scheduler retries later.
type Publisher interface {
	Post(ctx context.Context, kind, bot string, req publisherv1.PostRequest) (publisherv1.PostReply, error)
	Unpost(ctx context.Context, kind, bot string, req publisherv1.UnpostRequest) (publisherv1.UnpostReply, error)
	Ask(ctx context.Context, kind, bot string, req publisherv1.AskRequest) (publisherv1.AskReply, error)
	// LinkCreate makes a named invite link; joinRequest asks for one that
	// creates a join request instead of admitting (the campaign's shared
	// link), and the reply confirms whether Telegram made it so.
	LinkCreate(ctx context.Context, chat int64, name string, expires time.Time, joinRequest bool) (memberv1.LinkReply, error)
	LinkRevoke(ctx context.Context, chat int64, url string) error
}

// Post asks a bot to publish an ad.
func (n *NATS) Post(ctx context.Context, kind, bot string, req publisherv1.PostRequest) (publisherv1.PostReply, error) {
	if err := publisherv1.ValidBot(kind, bot); err != nil {
		return publisherv1.PostReply{}, err
	}
	if err := req.Validate(); err != nil {
		return publisherv1.PostReply{}, err
	}
	return natsx.Request[publisherv1.PostRequest, publisherv1.PostReply](ctx, n.conn, publisherv1.PostSubject(kind, bot), req)
}

// Unpost asks a bot to delete a posted ad.
func (n *NATS) Unpost(ctx context.Context, kind, bot string, req publisherv1.UnpostRequest) (publisherv1.UnpostReply, error) {
	if err := publisherv1.ValidBot(kind, bot); err != nil {
		return publisherv1.UnpostReply{}, err
	}
	if err := req.Validate(); err != nil {
		return publisherv1.UnpostReply{}, err
	}
	return natsx.Request[publisherv1.UnpostRequest, publisherv1.UnpostReply](ctx, n.conn, publisherv1.UnpostSubject(kind, bot), req)
}

// Ask asks the owner, in private chat, whether to post.
func (n *NATS) Ask(ctx context.Context, kind, bot string, req publisherv1.AskRequest) (publisherv1.AskReply, error) {
	if err := publisherv1.ValidBot(kind, bot); err != nil {
		return publisherv1.AskReply{}, err
	}
	if err := req.Validate(); err != nil {
		return publisherv1.AskReply{}, err
	}
	return natsx.Request[publisherv1.AskRequest, publisherv1.AskReply](ctx, n.conn, publisherv1.AskSubject(kind, bot), req)
}

// LinkCreate asks the member-bot for a named invite link into the advertiser's channel.
func (n *NATS) LinkCreate(ctx context.Context, chat int64, name string, expires time.Time, joinRequest bool) (memberv1.LinkReply, error) {
	req := memberv1.LinkCreateRequest{Caller: n.serviceID, ChatID: chat, Name: name, ExpiresAt: expires, CreatesJoinRequest: joinRequest}
	if err := req.Validate(); err != nil {
		return memberv1.LinkReply{}, fmt.Errorf("clients: link create: %w", err)
	}
	r, err := natsx.Request[memberv1.LinkCreateRequest, memberv1.LinkReply](ctx, n.conn, memberv1.SubjLinkCreate, req)
	return r, err
}

// LinkRevoke revokes a link.
func (n *NATS) LinkRevoke(ctx context.Context, chat int64, url string) error {
	req := memberv1.LinkRevokeRequest{Caller: n.serviceID, ChatID: chat, URL: url}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("clients: link revoke: %w", err)
	}
	_, err := natsx.Request[memberv1.LinkRevokeRequest, struct{}](ctx, n.conn, memberv1.SubjLinkRevoke, req)
	return err
}
