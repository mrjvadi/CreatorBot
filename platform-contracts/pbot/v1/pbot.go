// Package pbotv1 is what the platform's own Telegram bots (creator, wallet,
// ads) and the platformbots service say to each other: which features are on,
// who was seen, and whether a person still has channels to join. The bots keep no database of their own.
//
// Every subject names one bot, so the NATS account of a bot reaches only its
// own data.
package pbotv1

import (
	"encoding/json"
	"time"
)

// The bots.
const (
	Creator = "creator"
	Wallet  = "wallet"
	Ads     = "ads"
)

// Bots lists them in the order the panel shows them.
func Bots() []string { return []string{Creator, Wallet, Ads} }

// Service is the service name a bot signs its requests with.
func Service(bot string) string { return bot + "bot" }

// SubjConfig — query. ConfigRequest → ConfigReply.
func SubjConfig(bot string) string { return "svc.v1.pbot." + bot + ".config" }

// SubjSeen — event. Seen. A lost one only delays a user's "last seen".
func SubjSeen(bot string) string { return "evt.v1.pbot." + bot + ".seen" }

// SubjGate — query. GateRequest → GateReply: may this person go on?
// A bot that gets no answer lets them through.
func SubjGate(bot string) string { return "svc.v1.pbot." + bot + ".gate" }

// The feature keys.
const (
	// KeyActive off stops the bot; what stays open is listed by each bot.
	KeyActive      = "active"
	KeyCustomEmoji = "custom_emoji"
	// KeyForceJoin asks people to join the operator's channels before the
	// actions JoinWalled names.
	KeyForceJoin = "force_join"
	// KeyBroadcast off sends nothing to the bot's users: a running message
	// waits where it is.
	KeyBroadcast = "broadcast"
	// KeyRichPages shows pages with real tables and folding sections. It
	// closes nothing: a bot only picks the form it sends.
	KeyRichPages = "rich_pages"
	// KeyOwnButtons off sends none of the buttons the operator added; their
	// place in the layout stays. It closes no route. It is products/kit
	// features.OwnButtonsKey.
	KeyOwnButtons = "own_buttons"

	KeyTopup    = "topup"
	KeyTransfer = "transfer"
	KeyWithdraw = "withdraw"

	KeyShop         = "shop"
	KeyPackages     = "packages"
	KeyBotSettings  = "bot_settings"
	KeyPanelLink    = "panel_link"
	KeyNewCampaign  = "new_campaign"
	KeyFundCampaign = "fund_campaign"
	KeyReports      = "reports"
)

// Keys lists a bot's switches in the order the panel shows them.
func Keys(bot string) []string {
	switch bot {
	case Wallet:
		return []string{KeyActive, KeyTopup, KeyTransfer, KeyWithdraw, KeyBroadcast, KeyForceJoin, KeyOwnButtons, KeyCustomEmoji, KeyRichPages}
	case Creator:
		return []string{KeyActive, KeyShop, KeyPackages, KeyBotSettings, KeyPanelLink, KeyBroadcast, KeyForceJoin, KeyOwnButtons, KeyCustomEmoji, KeyRichPages}
	case Ads:
		return []string{KeyActive, KeyNewCampaign, KeyFundCampaign, KeyReports, KeyBroadcast, KeyForceJoin, KeyOwnButtons, KeyCustomEmoji, KeyRichPages}
	}
	return nil
}

// Default is the state of a switch nobody has chosen, and the state a bot uses
// when it has never heard from the service: what the bot did before
// there were switches, and the operator's animated emoji. Forced join and the
// rich pages wait to be turned on.
func Default(key string) bool {
	return key != KeyForceJoin && key != KeyRichPages
}

// JoinWalled reports whether forced join stands in front of what key switches:
// only starting to spend or send. What is one's own (balance, requests,
// reports, a panel login), taking money out, renewing what one already has and
// anything already confirmed are never behind it.
func JoinWalled(key string) bool {
	switch key {
	case KeyTopup, KeyTransfer, KeyShop, KeyPackages, KeyNewCampaign, KeyFundCampaign:
		return true
	}
	return false
}

// Caller authenticates the asking bot (servicekey).
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// ConfigRequest asks for a bot's configuration.
type ConfigRequest struct {
	Caller Caller `json:"caller"`
	// Declaration is the screens and buttons the asking bot has, for the
	// operator's editor. An older bot sends none.
	Declaration json.RawMessage `json:"declaration,omitempty"`
}

// ConfigReply is the state of every switch of that bot.
type ConfigReply struct {
	Features map[string]bool `json:"features"`
	// Join is true when there is something to join: the bot asks the gate
	// only then.
	Join bool `json:"join"`
	// Buttons is how the operator arranged the bot's buttons; nil (an older
	// service, or nothing arranged) means as declared.
	Buttons *Arrangement `json:"buttons,omitempty"`
}

// Arrangement is the operator's changes to a bot's buttons, in the stored form
// of products/kit/bottext: labels, colours, layouts and own buttons by key.
type Arrangement struct {
	Version   int64                     `json:"version"`
	Overrides map[string]ButtonOverride `json:"overrides"`
}

// ButtonOverride is one changed key.
type ButtonOverride struct {
	Value  *string `json:"value,omitempty"`
	Hidden bool    `json:"hidden,omitempty"`
}

// Seen says a person used the bot.
type Seen struct {
	Caller Caller `json:"caller"`
	User   int64  `json:"user"`
}

// GateRequest asks about one person.
type GateRequest struct {
	Caller Caller `json:"caller"`
	User   int64  `json:"user"`
}

// GateItem is one channel to join, as a button.
type GateItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// GateReply says whether the person may go on; Items are what to join when not.
type GateReply struct {
	Open  bool       `json:"open"`
	Items []GateItem `json:"items"`
}

// Broadcasts: platformbots keeps the queue and the counts, the bot that owns
// the token does the sending.

// SubjBroadcastClaim — query. BroadcastClaim → BroadcastClaimReply.
func SubjBroadcastClaim(bot string) string { return "svc.v1.pbot." + bot + ".broadcast.claim" }

// SubjBroadcastSettle — command. BroadcastSettle → BroadcastSettleReply.
func SubjBroadcastSettle(bot string) string { return "svc.v1.pbot." + bot + ".broadcast.settle" }

// The operations of BroadcastClaim.
const (
	OpRunning = "running" // the broadcast to send now, if any
	OpRecover = "recover" // count claims nobody settled as unknown
	OpClaim   = "claim"   // take the next person
)

// The operations of BroadcastSettle.
const (
	OpSettle  = "settle"
	OpRelease = "release"
	OpFinish  = "finish"
	OpHalt    = "halt"
	OpFail    = "fail"
)

// BroadcastClaim asks for work; ID names the broadcast except for OpRunning.
type BroadcastClaim struct {
	Caller Caller `json:"caller"`
	Op     string `json:"op"`
	ID     int64  `json:"id,omitempty"`
}

// BroadcastClaimReply: Found false means there is nothing to do.
type BroadcastClaimReply struct {
	Found       bool       `json:"found"`
	ID          int64      `json:"id,omitempty"`
	Text        string     `json:"text,omitempty"`
	ButtonTitle string     `json:"button_title,omitempty"`
	ButtonURL   string     `json:"button_url,omitempty"`
	WaitUntil   *time.Time `json:"wait_until,omitempty"`
	User        int64      `json:"user,omitempty"`
	Recovered   int        `json:"recovered,omitempty"`
}

// BroadcastSettle reports what became of a person or of the run.
type BroadcastSettle struct {
	Caller Caller    `json:"caller"`
	Op     string    `json:"op"`
	ID     int64     `json:"id"`
	User   int64     `json:"user,omitempty"`
	State  string    `json:"state,omitempty"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason,omitempty"`
}

// BroadcastSettleReply confirms the report was written.
type BroadcastSettleReply struct{}
