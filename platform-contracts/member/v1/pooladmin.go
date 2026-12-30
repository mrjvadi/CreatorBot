package memberv1

import (
	"fmt"
	"regexp"
	"strings"
)

// The operator's changes to the pool. Only the panel may publish these, and
// only the add request ever carries a token; no reply does.
const (
	// producer: panel · consumer: member-bot · timeout: 15s · retry: safe (a repeat is already_exists)
	SubjAdminPoolAdd = "svc.v1.member.admin.pool.add"
	// producer: panel · consumer: member-bot · timeout: 15s · retry: safe
	SubjAdminPoolTest = "svc.v1.member.admin.pool.test"
	// producer: panel · consumer: member-bot · timeout: 20s · retry: safe
	SubjAdminPoolPreview = "svc.v1.member.admin.pool.preview"
	// producer: panel · consumer: member-bot · timeout: 20s · retry: safe (a repeat is not_found)
	SubjAdminPoolRemove = "svc.v1.member.admin.pool.remove"
	// producer: panel · consumer: member-bot · timeout: 3s · retry: safe
	SubjAdminPoolSuggest = "svc.v1.member.admin.pool.suggest"
)

// Where a pool bot's token comes from.
const (
	SourceEnv   = "env"
	SourcePanel = "panel"
)

// The reasons a change is refused with.
const (
	ReasonPoolStoreOff  = "pool_store_off" // no database or no token key
	ReasonTokenRejected = "token_rejected" // Telegram refused the token
	ReasonCoversChats   = "covers_chats"   // removal needs confirmation
	ReasonEnvBot        = "env_bot"        // configured on the server, not changeable here
)

// MaxCampaignChats bounds the chats a preview or removal may name.
const MaxCampaignChats = 500

var tokenShape = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)

// PoolAddRequest adds a bot by its token.
type PoolAddRequest struct {
	Caller string `json:"caller"`
	Actor  int64  `json:"actor"`
	Token  string `json:"token"`
	// Poster adds the poster role; NoMember leaves the bot out of join counting.
	Poster   bool `json:"poster,omitempty"`
	NoMember bool `json:"no_member,omitempty"`
}

// Validate checks the request. Its errors never quote the token.
func (r PoolAddRequest) Validate() error {
	if err := who(r.Caller, r.Actor); err != nil {
		return err
	}
	if r.NoMember && !r.Poster {
		return fmt.Errorf("memberv1: a bot needs at least one role")
	}
	if !tokenShape.MatchString(r.Token) {
		return fmt.Errorf("memberv1: that is not a bot token")
	}
	return nil
}

// PoolBotRequest names one bot: test it.
type PoolBotRequest struct {
	Caller string `json:"caller"`
	Actor  int64  `json:"actor"`
	BotID  int64  `json:"bot_id"`
}

// Validate checks the request.
func (r PoolBotRequest) Validate() error { return oneBot(r.Caller, r.Actor, r.BotID) }

// PoolSuggestRequest turns "offered to advertisers" on or off.
type PoolSuggestRequest struct {
	Caller string `json:"caller"`
	Actor  int64  `json:"actor"`
	BotID  int64  `json:"bot_id"`
	On     bool   `json:"on"`
}

// Validate checks the request.
func (r PoolSuggestRequest) Validate() error { return oneBot(r.Caller, r.Actor, r.BotID) }

// PoolRemoveRequest previews or removes a bot. CampaignChats are the chats of
// the campaigns running now, which only ads knows.
type PoolRemoveRequest struct {
	Caller        string  `json:"caller"`
	Actor         int64   `json:"actor"`
	BotID         int64   `json:"bot_id"`
	CampaignChats []int64 `json:"campaign_chats"`
	// Confirm removes a bot that is the only cover of some chats.
	Confirm bool `json:"confirm,omitempty"`
}

// Validate checks the request.
func (r PoolRemoveRequest) Validate() error {
	if err := oneBot(r.Caller, r.Actor, r.BotID); err != nil {
		return err
	}
	if len(r.CampaignChats) > MaxCampaignChats {
		return fmt.Errorf("memberv1: at most %d campaign chats", MaxCampaignChats)
	}
	return nil
}

func who(caller string, actor int64) error {
	switch {
	case strings.TrimSpace(caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case actor <= 0:
		return fmt.Errorf("memberv1: actor is required")
	}
	return nil
}

func oneBot(caller string, actor, bot int64) error {
	if err := who(caller, actor); err != nil {
		return err
	}
	if bot <= 0 {
		return fmt.Errorf("memberv1: bot id is required")
	}
	return nil
}

// PoolRisk is what only the named bot covers, and so would be lost with it.
type PoolRisk struct {
	// Chats is how many known chats no other bot covers.
	Chats int `json:"chats"`
	// CampaignChats are those among them with a running campaign.
	CampaignChats []int64 `json:"campaign_chats"`
	// LockChats are those a bot other than ads checked members in lately
	// (join locks).
	LockChats int `json:"lock_chats"`
	// PublisherChannels are channels this bot posts ads in.
	PublisherChannels int `json:"publisher_channels"`
	// Unchecked chats are ones Telegram did not answer about.
	Unchecked int `json:"unchecked"`
}

// Any reports whether removing the bot would lose something, or might.
func (r PoolRisk) Any() bool {
	return r.Chats > 0 || r.PublisherChannels > 0 || r.Unchecked > 0
}

// PoolActionReply is the bot a change was about.
type PoolActionReply struct {
	Bot PoolBot `json:"bot"`
}

// PoolPreviewReply is what a removal would lose.
type PoolPreviewReply struct {
	Bot  PoolBot  `json:"bot"`
	Risk PoolRisk `json:"risk"`
}
