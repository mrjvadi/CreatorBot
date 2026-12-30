package memberv1

import "fmt"

// The roles a pool bot can have. Member counts joins and serves publisher
// channels; poster posts for customers whose own bot cannot.
const (
	RoleMember = "member"
	RolePoster = "poster"
)

// Operator changes of the poster role. Only the panel publishes them.
const (
	// producer: panel · consumer: member-bot · timeout: 15s · retry: safe
	SubjAdminPoolRoles = "svc.v1.member.admin.pool.roles"
	// producer: panel · consumer: member-bot · timeout: 20s · retry: safe
	SubjAdminPoolProbe = "svc.v1.member.admin.pool.probe"
	// producer: panel · consumer: member-bot · timeout: 3s · retry: safe
	SubjAdminPoolPoster = "svc.v1.member.admin.pool.poster"
)

// Why a probe could not say anything about a part.
const (
	ProbeNeedsStart   = "needs_start"   // the operator has not pressed Start on the bot
	ProbeNeedsChannel = "needs_channel" // the bot is in no channel the operator administers
	ProbeRefused      = "refused"       // Telegram refused the test message
)

// PoolRolesRequest sets what one bot is for.
type PoolRolesRequest struct {
	Caller string `json:"caller"`
	Actor  int64  `json:"actor"`
	BotID  int64  `json:"bot_id"`
	Member bool   `json:"member"`
	Poster bool   `json:"poster"`
}

// Validate checks the request.
func (r PoolRolesRequest) Validate() error {
	if !r.Member && !r.Poster {
		return fmt.Errorf("memberv1: a bot needs at least one role")
	}
	return oneBot(r.Caller, r.Actor, r.BotID)
}

// PoolProbeReply is the bot after a probe, and why a part stayed unknown.
type PoolProbeReply struct {
	Bot           PoolBot `json:"bot"`
	GroupsReason  string  `json:"groups_reason,omitempty"`
	ChannelReason string  `json:"channels_reason,omitempty"`
}

// PoolPosterRequest switches posting through helpers on or off.
type PoolPosterRequest struct {
	Caller string `json:"caller"`
	Actor  int64  `json:"actor"`
	On     bool   `json:"on"`
}

// Validate checks the request.
func (r PoolPosterRequest) Validate() error { return who(r.Caller, r.Actor) }

// PoolPosterReply is the switch now.
type PoolPosterReply struct {
	On bool `json:"on"`
}
