package clients

import (
	"context"
	"fmt"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Standing is the member service's answer about who watches a chat: whether
// one of its bots is an administrator there with the right to invite, which
// bots, and which bots an advertiser could add. The service never guesses:
// when it cannot ask, the caller gets an error and keeps what it knew.
type Standing interface {
	// Standing asks whether the pool covers a chat.
	Standing(ctx context.Context, chatID int64) (StandingInfo, error)
	// Suggest returns up to n pool bots, least loaded first.
	Suggest(ctx context.Context, n int) ([]SuggestedBot, error)
	// Pool lists every pool bot with its load and health, for operators.
	Pool(ctx context.Context) ([]PoolBot, error)
}

// StandingInfo is one chat's coverage.
type StandingInfo struct {
	Covered bool
	Bots    []string // usernames of the pool bots that are admin there with the invite right
	NoRight []string // pool bots seen without it
}

// SuggestedBot is a pool bot an advertiser can add to their channel.
type SuggestedBot struct {
	Username      string
	Chats         int
	ChecksPerHour int
	AddURL        string
}

// PoolBot is a pool bot as an operator sees it.
type PoolBot struct {
	Username      string
	Chats         int
	ChecksPerHour int
	Healthy       bool
}

// Standing asks the member service about one chat.
func (n *NATS) Standing(ctx context.Context, chatID int64) (StandingInfo, error) {
	if chatID == 0 {
		return StandingInfo{}, fmt.Errorf("clients: standing: chat id is required")
	}
	r, err := natsx.Request[memberv1.StandingRequest, memberv1.StandingReply](ctx, n.conn, memberv1.SubjStanding, memberv1.StandingRequest{Caller: n.serviceID, ChatID: chatID})
	if err != nil {
		return StandingInfo{}, err
	}
	out := StandingInfo{Covered: r.Covered}
	for _, b := range r.Bots {
		if b.Admin && b.CanInvite {
			out.Bots = append(out.Bots, b.Username)
		} else {
			out.NoRight = append(out.NoRight, b.Username)
		}
	}
	return out, nil
}

// Suggest asks for the n least-loaded pool bots.
func (n *NATS) Suggest(ctx context.Context, count int) ([]SuggestedBot, error) {
	r, err := natsx.Request[memberv1.SuggestRequest, memberv1.SuggestReply](ctx, n.conn, memberv1.SubjSuggest, memberv1.SuggestRequest{Caller: n.serviceID, N: count})
	if err != nil {
		return nil, err
	}
	out := make([]SuggestedBot, 0, len(r.Bots))
	for _, b := range r.Bots {
		out = append(out, SuggestedBot{Username: b.Username, Chats: b.Chats, ChecksPerHour: b.ChecksPerHour, AddURL: b.AddURL})
	}
	return out, nil
}

// Pool asks for the whole pool.
func (n *NATS) Pool(ctx context.Context) ([]PoolBot, error) {
	r, err := natsx.Request[memberv1.PoolRequest, memberv1.PoolReply](ctx, n.conn, memberv1.SubjAdminPool, memberv1.PoolRequest{Caller: n.serviceID})
	if err != nil {
		return nil, err
	}
	out := make([]PoolBot, 0, len(r.Bots))
	for _, b := range r.Bots {
		out = append(out, PoolBot{Username: b.Username, Chats: b.Chats, ChecksPerHour: b.ChecksPerHour, Healthy: b.Healthy})
	}
	return out, nil
}
