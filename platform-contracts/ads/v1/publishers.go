package adsv1

import (
	"fmt"
	"strings"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
)

// Publishers and verification: the operator's and the chat owners' view of the
// channel/group publishing system and of the platform-wide quality score.
// Operator subjects take Caller and are asked by the panel only; owner
// subjects carry the owner's Telegram id and are asked by the panel on the
// signed-in user's behalf.

// Operator subjects.
const (
	SubjPublisherChats  = "svc.v1.ads.publisher.chats"       // PublisherListRequest → PublisherChatList
	SubjPublisherChat   = "svc.v1.ads.publisher.chat"        // PublisherChatRequest → PublisherChatDetail
	SubjPublisherDecide = "svc.v1.ads.publisher.review"      // PublisherDecide → publisherv1.Chat
	SubjPublisherUpdate = "svc.v1.ads.publisher.chat.update" // PublisherUpdate → publisherv1.Chat
	SubjGroupTiers      = "svc.v1.ads.publisher.tiers"       // AdminRequest → GroupTierTable
	SubjSaveGroupTiers  = "svc.v1.ads.publisher.tiers.save"  // SaveGroupTiers → GroupTierTable
	SubjBan             = "svc.v1.ads.ban"                   // BanRequest → Ban
	SubjUnban           = "svc.v1.ads.unban"                 // BanRequest → Ban
	SubjBans            = "svc.v1.ads.bans"                  // BansRequest → BanList
	SubjVerifySource    = "svc.v1.ads.verify.source"         // VerifySourceRequest → SourceVerification
	SubjVerifyUser      = "svc.v1.ads.verify.user"           // VerifyUserRequest → UserVerification
	SubjAudit           = "svc.v1.ads.audit"                 // AuditRequest → AuditPage
)

// Owner subjects (a person who owns chats).
const (
	SubjMyChats      = "svc.v1.ads.publisher.mine"          // MyChatsRequest → MyChatList
	SubjMyChatUpdate = "svc.v1.ads.publisher.mine.update"   // MyChatUpdate → MyChat
	SubjMyEarnings   = "svc.v1.ads.publisher.mine.earnings" // MyChatsRequest → MyEarnings
)

// OperatorSubjects lists every operator subject of this file, for roles and tests.
func OperatorSubjects() []string {
	return []string{
		SubjPublisherChats, SubjPublisherChat, SubjPublisherDecide, SubjPublisherUpdate,
		SubjGroupTiers, SubjSaveGroupTiers, SubjBan, SubjUnban, SubjBans,
		SubjVerifySource, SubjVerifyUser, SubjAudit,
	}
}

// OwnerSubjects lists every owner subject of this file.
func OwnerSubjects() []string { return []string{SubjMyChats, SubjMyChatUpdate, SubjMyEarnings} }

// MaxPage bounds a page of any listing here.
const MaxPage = 200

func checkPage(limit int) error {
	if limit < 0 || limit > MaxPage {
		return fmt.Errorf("adsv1: limit must be 0..%d", MaxPage)
	}
	return nil
}

// ── publisher chats ────────────────────────────────────────────────────────

// PublisherListRequest lists chats. Empty filters match everything. Cursor is
// the Next of the previous page.
type PublisherListRequest struct {
	Caller Caller `json:"caller"`
	Kind   string `json:"kind,omitempty"`
	State  string `json:"state,omitempty"`
	Query  string `json:"query,omitempty"` // title, username or owner id
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// Validate checks the request.
func (r PublisherListRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Kind != "" && !publisherv1.ValidKind(r.Kind) {
		return fmt.Errorf("adsv1: unknown chat kind %q", r.Kind)
	}
	if r.State != "" && !publisherv1.ValidState(r.State) {
		return fmt.Errorf("adsv1: unknown chat state %q", r.State)
	}
	return checkPage(r.Limit)
}

// PublisherChatRow is a chat in a list, with what the operator wants beside it.
type PublisherChatRow struct {
	Chat   publisherv1.Chat `json:"chat"`
	Earned Money            `json:"earned"` // paid to the owner so far
	Joins  int              `json:"joins"`
	// QTrend is the last days' Q, oldest first, for a sparkline.
	QTrend []float64 `json:"q_trend,omitempty"`
}

// PublisherChatList is a page of chats.
type PublisherChatList struct {
	Items []PublisherChatRow `json:"items"`
	Total int                `json:"total"`
	Next  string             `json:"next,omitempty"`
}

// PublisherChatRequest names one chat.
type PublisherChatRequest struct {
	Caller Caller `json:"caller"`
	ChatID int64  `json:"chat_id"`
}

// Validate checks the request.
func (r PublisherChatRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.ChatID == 0 {
		return fmt.Errorf("adsv1: chat id is required")
	}
	return nil
}

// ScoreDay is one day of a source's score history.
type ScoreDay struct {
	Day   string  `json:"day"` // YYYY-MM-DD
	Score int     `json:"score"`
	Label string  `json:"label"`
	Q     float64 `json:"q"`
}

// PublisherChatDetail is one chat with its recent history.
type PublisherChatDetail struct {
	Chat       publisherv1.Chat           `json:"chat"`
	Earned     Money                      `json:"earned"`
	Pending    Money                      `json:"pending"`
	Posts      int                        `json:"posts"`
	Joins      int                        `json:"joins"`
	Voided     int                        `json:"voided"`
	History    []ScoreDay                 `json:"history,omitempty"`
	LastReport *publisherv1.GroupActivity `json:"last_report,omitempty"`
}

// PublisherDecide approves or rejects a channel under review. Approving needs
// a positive Rate; the rate stays editable through PublisherUpdate.
type PublisherDecide struct {
	Caller  Caller `json:"caller"`
	ChatID  int64  `json:"chat_id"`
	Approve bool   `json:"approve"`
	Rate    *Money `json:"rate,omitempty"`
	By      string `json:"by"`
	Note    string `json:"note,omitempty"`
}

// Validate checks the decision.
func (r PublisherDecide) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.ChatID == 0:
		return fmt.Errorf("adsv1: chat id is required")
	case r.By == "":
		return fmt.Errorf("adsv1: by is required")
	case r.Approve && (r.Rate == nil || r.Rate.Asset == "" || r.Rate.Minor <= 0):
		return fmt.Errorf("adsv1: approving a channel needs a positive rate")
	}
	return nil
}

// PublisherUpdate edits a chat's operator-owned fields. A nil field is unchanged.
type PublisherUpdate struct {
	Caller Caller  `json:"caller"`
	ChatID int64   `json:"chat_id"`
	By     string  `json:"by"`
	Rate   *Money  `json:"rate,omitempty"`
	Tier   *string `json:"tier,omitempty"`
	// Enabled true makes the chat active, false disables it.
	Enabled  *bool `json:"enabled,omitempty"`
	DailyCap *int  `json:"daily_cap,omitempty"`
}

// Validate checks the update.
func (r PublisherUpdate) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.ChatID == 0:
		return fmt.Errorf("adsv1: chat id is required")
	case r.By == "":
		return fmt.Errorf("adsv1: by is required")
	case r.Rate != nil && (r.Rate.Asset == "" || r.Rate.Minor < 0):
		return fmt.Errorf("adsv1: rate must be a non-negative amount of a named asset")
	case r.Tier != nil && *r.Tier != "" && !validSlug(*r.Tier):
		return fmt.Errorf("adsv1: tier must be a lowercase slug")
	case r.DailyCap != nil && (*r.DailyCap < 0 || *r.DailyCap > publisherv1.MaxDailyCap):
		return fmt.Errorf("adsv1: daily cap must be 0..%d", publisherv1.MaxDailyCap)
	}
	return nil
}

func validSlug(s string) bool {
	return s != "" && s == strings.ToLower(s) && !strings.ContainsAny(s, " ./")
}

// ── group tiers ────────────────────────────────────────────────────────────

// GroupTier is a score band and what a group in it earns per 1000 joins.
type GroupTier struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	MinScore int    `json:"min_score"` // the band starts here, inclusive
	Rate     Money  `json:"rate"`      // minor units per 1000 joins
}

// GroupTierTable is the whole table, ordered by MinScore.
type GroupTierTable struct {
	Tiers []GroupTier `json:"tiers"`
}

// Validate checks the table: slug keys, scores strictly rising within 0..100,
// one asset, and rates that never fall as the score rises.
func (t GroupTierTable) Validate() error {
	if len(t.Tiers) == 0 {
		return fmt.Errorf("adsv1: at least one group tier is required")
	}
	prevScore, prevRate, seen := -1, int64(-1), map[string]bool{}
	asset := t.Tiers[0].Rate.Asset
	for i, g := range t.Tiers {
		switch {
		case !validSlug(g.Key) || seen[g.Key]:
			return fmt.Errorf("adsv1: tier %d key must be a unique lowercase slug", i)
		case g.MinScore < 0 || g.MinScore > 100 || g.MinScore <= prevScore:
			return fmt.Errorf("adsv1: tier %d min score must rise within 0..100", i)
		case g.Rate.Asset == "" || g.Rate.Asset != asset:
			return fmt.Errorf("adsv1: tier %d must use one named asset", i)
		case g.Rate.Minor < 0 || g.Rate.Minor < prevRate:
			return fmt.Errorf("adsv1: tier %d rate must not fall as score rises", i)
		}
		seen[g.Key] = true
		prevScore, prevRate = g.MinScore, g.Rate.Minor
	}
	return nil
}

// SaveGroupTiers replaces the table.
type SaveGroupTiers struct {
	Caller Caller         `json:"caller"`
	Table  GroupTierTable `json:"table"`
}

// Validate checks the request.
func (r SaveGroupTiers) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	return r.Table.Validate()
}

// ── bans ───────────────────────────────────────────────────────────────────

// Ban targets.
const (
	BanUser = "user"
	BanChat = "chat"
)

// BanRequest bans or unbans (by subject). For a chat, Void chooses what
// happens to what it has not been paid yet: true voids it, false holds it for
// the operator.
type BanRequest struct {
	Caller Caller `json:"caller"`
	Target string `json:"target"` // BanUser or BanChat
	ID     int64  `json:"id"`     // Telegram user id or chat id
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"`
	Void   bool   `json:"void,omitempty"`
}

// Validate checks the request.
func (r BanRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Target != BanUser && r.Target != BanChat:
		return fmt.Errorf("adsv1: ban target must be user or chat")
	case r.ID == 0:
		return fmt.Errorf("adsv1: id is required")
	case r.By == "":
		return fmt.Errorf("adsv1: by is required")
	}
	return nil
}

// Ban is a ban record. Active is false after an unban; the record stays.
type Ban struct {
	Target   string    `json:"target"`
	ID       int64     `json:"id"`
	By       string    `json:"by"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
	Active   bool      `json:"active"`
	LiftedBy string    `json:"lifted_by,omitempty"`
	LiftedAt time.Time `json:"lifted_at,omitempty"`
	Voided   int       `json:"voided,omitempty"` // rows voided by the ban
}

// BansRequest lists bans.
type BansRequest struct {
	Caller Caller `json:"caller"`
	Target string `json:"target,omitempty"`
	Active bool   `json:"active,omitempty"` // only active ones
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// Validate checks the request.
func (r BansRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Target != "" && r.Target != BanUser && r.Target != BanChat {
		return fmt.Errorf("adsv1: ban target must be user or chat")
	}
	return checkPage(r.Limit)
}

// BanList is a page of bans.
type BanList struct {
	Items []Ban  `json:"items"`
	Next  string `json:"next,omitempty"`
}

// ── verification ───────────────────────────────────────────────────────────

// Labels, from best to worst. Suspicious and worse earn nothing and get no posts.
const (
	LabelTrusted    = "trusted"
	LabelNormal     = "normal"
	LabelSuspicious = "suspicious"
	LabelHighRisk   = "high_risk"
)

// Reason keys of a source or user score (spec §1.2, §1.3). The panel
// translates them; an unknown key is shown as is.
const (
	ReasonInstantClicks = "instant_clicks"
	ReasonFixedDelay    = "fixed_delay"
	ReasonSameHour      = "same_hour"
	ReasonShortStays    = "short_stays"
	ReasonLowRetention  = "low_retention"
	ReasonMassJoin      = "mass_join"
	ReasonFarmUsers     = "farm_users"
	ReasonThinAccounts  = "thin_accounts"
	ReasonCountSpikes   = "count_spikes"
	ReasonLowReach      = "low_reach"
)

// Reason is one thing that cost a source or user points. Value is the
// measured share or count, Points what it cost.
type Reason struct {
	Key    string  `json:"key"`
	Value  float64 `json:"value"`
	Points int     `json:"points"`
}

// JoinSample is one recent join, with its reaction delay.
type JoinSample struct {
	User         int64     `json:"user"`
	Source       string    `json:"source"`
	Campaign     int64     `json:"campaign"`
	PostedAt     time.Time `json:"posted_at,omitempty"`
	ClickedAt    time.Time `json:"clicked_at"`
	DelaySeconds int64     `json:"delay_s"`
	Left         bool      `json:"left,omitempty"`
	VoidReason   string    `json:"void_reason,omitempty"`
}

// VerifySourceRequest asks for one source: "inst-…", "chan:<id>" or "grp:<id>".
type VerifySourceRequest struct {
	Caller Caller `json:"caller"`
	Source string `json:"source"`
	Days   int    `json:"days,omitempty"` // history length, 0 = 30
	Recent int    `json:"recent,omitempty"`
}

// ValidSource reports whether s is a source key.
func ValidSource(s string) bool {
	for _, p := range []string{"inst-", "chan:", "grp:"} {
		if rest, ok := strings.CutPrefix(s, p); ok && rest != "" && !strings.ContainsAny(rest, " \t\n") {
			return true
		}
	}
	return false
}

// Validate checks the request.
func (r VerifySourceRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !ValidSource(r.Source):
		return fmt.Errorf("adsv1: source must be inst-…, chan:<id> or grp:<id>")
	case r.Days < 0 || r.Days > 365:
		return fmt.Errorf("adsv1: days must be 0..365")
	}
	return checkPage(r.Recent)
}

// SourceVerification is everything the operator sees about one source.
type SourceVerification struct {
	Source  string       `json:"source"`
	Kind    string       `json:"kind"` // bot, channel or group
	Score   int          `json:"score"`
	Label   string       `json:"label"`
	Q       float64      `json:"q"`
	Reasons []Reason     `json:"reasons"`
	History []ScoreDay   `json:"history"`
	Recent  []JoinSample `json:"recent"`
	Banned  bool         `json:"banned,omitempty"`
}

// VerifyUserRequest asks for one Telegram user.
type VerifyUserRequest struct {
	Caller Caller `json:"caller"`
	User   int64  `json:"user"`
	Recent int    `json:"recent,omitempty"`
}

// Validate checks the request.
func (r VerifyUserRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.User == 0 {
		return fmt.Errorf("adsv1: user is required")
	}
	return checkPage(r.Recent)
}

// UserVerification is the platform-wide score of one user.
type UserVerification struct {
	User    int64        `json:"user"`
	Score   int          `json:"score"`
	Label   string       `json:"label"`
	Reasons []Reason     `json:"reasons"`
	Recent  []JoinSample `json:"recent"`
	Banned  bool         `json:"banned"`
	Joins   int          `json:"joins"`
	Voided  int          `json:"voided"`
}

// ── audit ──────────────────────────────────────────────────────────────────

// Audit scopes.
const (
	AuditByCampaign = "campaign"
	AuditByChat     = "chat"
	AuditByUser     = "user"
)

// Audit event kinds: every step that touched a campaign, a chat or a user.
const (
	AuditPost   = "post"
	AuditUnpost = "unpost"
	AuditAsk    = "ask"
	AuditAnswer = "answer"
	AuditLink   = "link"
	AuditJoin   = "join"
	AuditLeave  = "leave"
	AuditStay   = "stay_tier"
	AuditPayout = "payout"
	AuditHold   = "hold"
	AuditVoid   = "void"
	AuditBan    = "ban"
	AuditUnban  = "unban"
	AuditReview = "review"
	AuditRate   = "rate_change"
	AuditScore  = "score"
	// AuditPlatformButtons is an operator changing which bots carry the
	// platform's buttons; it is listed under that operator.
	AuditPlatformButtons = "platform_buttons"
	AuditTier            = "tier_reached"
)

// AuditRequest queries the append-only audit log. By picks the scope, ID its
// id (campaign id, chat id or Telegram user id). Kinds filters; From and To
// bound the time (zero = open). Cursor pages newest first.
type AuditRequest struct {
	Caller Caller    `json:"caller"`
	By     string    `json:"by"`
	ID     int64     `json:"id"`
	Kinds  []string  `json:"kinds,omitempty"`
	From   time.Time `json:"from,omitempty"`
	To     time.Time `json:"to,omitempty"`
	Limit  int       `json:"limit,omitempty"`
	Cursor string    `json:"cursor,omitempty"`
}

// Validate checks the query.
func (r AuditRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.By != AuditByCampaign && r.By != AuditByChat && r.By != AuditByUser:
		return fmt.Errorf("adsv1: audit scope must be campaign, chat or user")
	case r.ID == 0:
		return fmt.Errorf("adsv1: audit id is required")
	case !r.From.IsZero() && !r.To.IsZero() && r.To.Before(r.From):
		return fmt.Errorf("adsv1: audit range ends before it starts")
	case len(r.Kinds) > 20:
		return fmt.Errorf("adsv1: too many kinds")
	}
	return checkPage(r.Limit)
}

// AuditEvent is one line of the log.
type AuditEvent struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Actor    string    `json:"actor"` // service, operator or "user:<id>"
	Campaign int64     `json:"campaign,omitempty"`
	Chat     int64     `json:"chat,omitempty"`
	User     int64     `json:"user,omitempty"`
	Source   string    `json:"source,omitempty"`
	Amount   *Money    `json:"amount,omitempty"`
	// WalletKey is the idempotency key of the transfer, for a payout line.
	WalletKey string `json:"wallet_key,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// AuditPage is a page of the log, newest first.
type AuditPage struct {
	Items []AuditEvent `json:"items"`
	Next  string       `json:"next,omitempty"`
}

// ── owner's view ───────────────────────────────────────────────────────────

// MyChatsRequest names an owner. User is "user:<telegram id>".
type MyChatsRequest struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
}

// Validate checks the request.
func (r MyChatsRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if !strings.HasPrefix(r.User, "user:") {
		return fmt.Errorf("adsv1: user must be \"user:<telegram id>\"")
	}
	return nil
}

// MyChat is a chat as its owner sees it: no score, no Q, no tier.
type MyChat struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Username string `json:"username,omitempty"`
	Members  int    `json:"members"`
	// State is shown in words: measuring and review read as "pending", suspicious as "paused".
	State    string          `json:"state"`
	Approval string          `json:"approval"`
	Windows  []linkv1.Window `json:"windows,omitempty"`
	DailyCap int             `json:"daily_cap"`
	MaxCap   int             `json:"max_cap"` // the operator's ceiling for DailyCap
	Earned   Money           `json:"earned"`
	Pending  Money           `json:"pending"`
}

// MyChatList is an owner's chats, plus how to add the bots.
type MyChatList struct {
	Items []MyChat `json:"items"`
	// ChannelBotURL and GroupBotURL are the add-to-chat links.
	ChannelBotURL string `json:"channel_bot_url,omitempty"`
	GroupBotURL   string `json:"group_bot_url,omitempty"`
}

// MyChatUpdate changes what an owner may change. A nil field is unchanged.
type MyChatUpdate struct {
	Caller   Caller           `json:"caller"`
	User     string           `json:"user"`
	ChatID   int64            `json:"chat_id"`
	Approval *string          `json:"approval,omitempty"`
	Windows  *[]linkv1.Window `json:"windows,omitempty"` // an empty list means all day
	DailyCap *int             `json:"daily_cap,omitempty"`
}

// Validate checks the update.
func (r MyChatUpdate) Validate() error {
	if err := (MyChatsRequest{Caller: r.Caller, User: r.User}).Validate(); err != nil {
		return err
	}
	switch {
	case r.ChatID == 0:
		return fmt.Errorf("adsv1: chat id is required")
	case r.Approval != nil && !publisherv1.ValidApproval(*r.Approval):
		return fmt.Errorf("adsv1: unknown approval mode %q", *r.Approval)
	case r.DailyCap != nil && (*r.DailyCap < 0 || *r.DailyCap > publisherv1.MaxDailyCap):
		return fmt.Errorf("adsv1: daily cap must be 0..%d", publisherv1.MaxDailyCap)
	}
	if r.Windows != nil {
		return publisherv1.ValidateWindows(*r.Windows)
	}
	return nil
}

// ChatEarning is one chat's earnings.
type ChatEarning struct {
	ChatID  int64  `json:"chat_id"`
	Title   string `json:"title"`
	Earned  Money  `json:"earned"`
	Pending Money  `json:"pending"`
	Joins   int    `json:"joins"`
}

// MyEarnings is an owner's earnings across chats.
type MyEarnings struct {
	Total   Money         `json:"total"`
	Pending Money         `json:"pending"`
	Chats   []ChatEarning `json:"chats"`
}
