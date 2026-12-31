// Package adsv1 is the operator's and the console's contract with the ads
// service: what the platform sells (sponsor channels at a price per member),
// how each kind of bot converts (categories with a rate), how a member's
// stay is paid (tiers), the platform's cut (fee), and what was paid out.
//
// The ads service is also the other end of sponsor/v1: it answers
// svc.v1.sponsor.slots for products and consumes their membership events.
// This package is only the management surface over that.
//
// # The money
//
// A renter who grants the platform buttons on a paid bot is paid for every
// person their bot sends into a sponsor's chat: price per member × the bot
// category's rate × the share earned by how long the person stayed (tiers,
// from a minute to seven days) − the platform's fee. Settlement is daily and
// pays only what a member has newly earned since the last one, so a stay
// that lengthens keeps paying and a settlement replayed after a crash pays
// nothing twice.
package adsv1

import (
	"fmt"
	"strings"
	"time"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

// Service is the subject prefix.
const Service = "svc.v1.ads"

// Subjects. All request/reply; Caller is a service (creator/v1 style).
const (
	SubjCategories   = "svc.v1.ads.categories"    // AdminRequest → CategoryList
	SubjSaveCategory = "svc.v1.ads.category.save" // SaveCategory → Category
	SubjCampaigns    = "svc.v1.ads.campaigns"     // AdminRequest → CampaignList
	SubjSaveCampaign = "svc.v1.ads.campaign.save" // SaveCampaign → Campaign
	SubjSettings     = "svc.v1.ads.settings"      // AdminRequest → Settings
	SubjSaveSettings = "svc.v1.ads.settings.save" // SaveSettings → Settings
	SubjSettlements  = "svc.v1.ads.settlements"   // SettlementsRequest → SettlementList
	SubjStats        = "svc.v1.ads.stats"         // AdminRequest → Stats
	SubjSettleNow    = "svc.v1.ads.settle"        // AdminRequest → SettleReply (run a settlement pass now)
	// Trust (AD-07): a held payout is released or voided by an operator.
	SubjReleaseSettlement = "svc.v1.ads.settlement.release" // SettlementAction → Settlement
	SubjVoidSettlement    = "svc.v1.ads.settlement.void"    // SettlementAction → Settlement

	// Console-facing: a renter's bot.
	SubjInstance    = "svc.v1.ads.instance"          // InstanceRequest → Instance
	SubjSetCategory = "svc.v1.ads.instance.category" // SetCategory → Instance

	// Advertisers: anyone with a channel and a wallet.
	SubjMyCampaigns    = "svc.v1.ads.campaigns.mine"  // ForUser → CampaignList
	SubjCreateCampaign = "svc.v1.ads.campaign.create" // CreateCampaign → Campaign (pending)
	SubjFundCampaign   = "svc.v1.ads.campaign.fund"   // FundCampaign → Campaign (wallet → escrow)
	SubjPauseCampaign  = "svc.v1.ads.campaign.pause"  // CampaignAction → Campaign (pause/resume)
	SubjDeleteCampaign = "svc.v1.ads.campaign.delete" // CampaignAction → Campaign (refunds the rest)
	SubjDecideCampaign = "svc.v1.ads.campaign.decide" // DecideCampaign → Campaign (operator)
	// SubjCampaignLink sets a join campaign's one shared link
	// (LAW-ADS-LINK-01): the advertiser's own private join-request link,
	// or empty to let the system make one. An advertiser's link is shown
	// to nobody until a real join request through it proves it.
	SubjCampaignLink = "svc.v1.ads.campaign.link" // SetCampaignLink → Campaign

	// Member-bot readiness: whether the platform's member-bot is admin in a
	// campaign's chat, and which bots the advertiser may add.
	SubjReadiness  = "svc.v1.ads.campaign.readiness" // ReadinessRequest → Readiness (owner or operator)
	SubjMemberPool = "svc.v1.ads.member.pool"        // AdminRequest → MemberPool (operator)

	// SubjCreativeGet returns a view campaign's photo bytes, so the panel can
	// serve them publicly at /m/ads/<sha256>.jpg. Any trusted service may ask.
	SubjCreativeGet = "svc.v1.ads.creative.get" // CreativeGet → CreativeImage

	SubjQueue = "ads-workers"
)

// Publishing defaults, applied by the ads service where a field is 0.
const (
	DefaultPostHours = 24
	MaxPostHours     = publisherv1.MaxPostHours
)

func validatePublishing(kind string, publishers bool, hours int) error {
	switch {
	case hours < 0 || hours > MaxPostHours:
		return fmt.Errorf("adsv1: post hours must be 1..%d", MaxPostHours)
	case publishers && kind == KindView:
		return fmt.Errorf("adsv1: only a join campaign can go to publishers")
	}
	return nil
}

// Caller identifies the calling service.
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// Validate checks the caller identified itself.
func (c Caller) Validate() error {
	switch {
	case c.ServiceID == "" || strings.ContainsAny(c.ServiceID, " \t\n"):
		return fmt.Errorf("adsv1: service_id is required")
	case c.ServiceKey == "":
		return fmt.Errorf("adsv1: service_key is required")
	}
	return nil
}

// Money is an amount on the wire.
type Money struct {
	Asset string `json:"asset"`
	Minor int64  `json:"minor"`
}

// AdminRequest is a bare authenticated request.
type AdminRequest struct {
	Caller Caller `json:"caller"`
}

// ── categories: what kind of bot ───────────────────────────────────────────

// Category is a kind of bot (a cinema channel's uploader, an adult one)
// with the rate its members are worth relative to a campaign's price.
// RateBps is basis points: 10000 is the full price, 5000 half.
type Category struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	RateBps     int    `json:"rate_bps"`
	Archived    bool   `json:"archived"`
	Instances   int    `json:"instances,omitempty"` // how many bots are in it, for the operator
}

// Validate checks a category.
func (c Category) Validate() error {
	switch {
	case c.ID == "" || c.ID != strings.ToLower(c.ID) || strings.ContainsAny(c.ID, " ./"):
		return fmt.Errorf("adsv1: category id must be a lowercase slug")
	case strings.TrimSpace(c.Title) == "":
		return fmt.Errorf("adsv1: category title is required")
	case c.RateBps < 0 || c.RateBps > 20000:
		return fmt.Errorf("adsv1: rate must be 0..20000 basis points")
	}
	return nil
}

// CategoryList lists categories.
type CategoryList struct {
	Items []Category `json:"items"`
}

// SaveCategory creates or updates one.
type SaveCategory struct {
	Caller   Caller   `json:"caller"`
	Category Category `json:"category"`
}

// ── campaigns: what the platform sells ─────────────────────────────────────

// Campaign is one sponsor chat and what a member of it is worth.
type Campaign struct {
	ID      int64  `json:"id"`
	ChatID  int64  `json:"chat_id"`
	Title   string `json:"title"`
	JoinURL string `json:"join_url"`

	// Kind is KindJoin or KindView.
	Kind string `json:"kind"`

	// PricePer100 is what the advertiser pays per 100 units (members for a
	// join campaign, unique views for a view campaign), before the category
	// rate and the fee. Earned for n units is floor(n × price / 100): the
	// remainder is never invented. Always TON.
	PricePer100 Money `json:"price_per_100"`

	// Creative is a view campaign's ad; nil for a join campaign.
	Creative *Creative `json:"creative,omitempty"`

	// Views is how many unique people have seen a view campaign.
	Views int `json:"views,omitempty"`

	// Main marks the platform's main sponsor: the seat every free bot
	// carries. At most one campaign is main.
	Main bool `json:"main"`

	// Advertiser is who pays ("user:<id>"), or "" for the platform's own
	// campaign, which has no budget to run out of.
	Advertiser string `json:"advertiser,omitempty"`

	// State: pending (awaiting an operator), active, paused, rejected,
	// exhausted (budget spent; funding reactivates), deleted.
	State string `json:"state"`

	// Budget is what the advertiser has put in, Spent what has gone to
	// renters and the platform, Refunded what went back. Remaining is
	// Budget − Spent − Refunded.
	Budget   Money  `json:"budget"`
	Spent    Money  `json:"spent"`
	Refunded Money  `json:"refunded"`
	Note     string `json:"note,omitempty"` // the operator's, on rejection

	// Readiness says whether the member-bot can count this chat's joins. A
	// campaign that is not covered is never placed on a bot and spends
	// nothing, whatever its State.
	Readiness string `json:"readiness"`

	// Publishers sends a join campaign to publishers' channels and groups too;
	// PostHours is how long each post stays up (1..MaxPostHours, 0 = the
	// service's default of DefaultPostHours, applied by ads, not here).
	Publishers bool `json:"publishers,omitempty"`
	PostHours  int  `json:"post_hours,omitempty"`

	// A join campaign has ONE shared join-request link for every bot
	// (LAW-ADS-LINK-01), made by the system or supplied by the advertiser;
	// JoinURL above is that link in listings, and which bot brought a
	// member is known from the signed click intent, not the link.
	// LinkSource is LinkSourceSystem or LinkSourceAdvertiser. LinkState
	// is "" once the link is active; before that LinkStatePending (being
	// made), LinkStateAwaitingTest (an advertiser's link no real join
	// request has proved yet) or LinkStateFailed. The campaign is shown
	// on a bot only once its link is active (or, during the move, through
	// the legacy link it already had).
	LinkState  string `json:"link_state,omitempty"`
	LinkSource string `json:"link_source,omitempty"`

	// Gap is set in listings while the member-bot is out of the chat, or is
	// checking it again after returning: counts and money are valid only up to
	// Gap.ValidUntil.
	Gap *CoverageGap `json:"gap,omitempty"`

	// Filled in listings.
	Members   int       `json:"members,omitempty"` // people inside now, through the platform
	Joined    int       `json:"joined,omitempty"`  // ever
	CreatedAt time.Time `json:"created_at"`
}

// Validate checks a campaign.
func (c Campaign) Validate() error {
	if err := validatePublishing(c.Kind, c.Publishers, c.PostHours); err != nil {
		return err
	}
	if c.PricePer100.Asset == "" || c.PricePer100.Minor < 0 {
		return fmt.Errorf("adsv1: price per 100 must be a non-negative amount of a named asset")
	}
	switch c.Kind {
	case KindView:
		if strings.TrimSpace(c.Title) == "" {
			return fmt.Errorf("adsv1: campaign title is required")
		}
		if c.Creative == nil {
			return fmt.Errorf("adsv1: a view campaign needs a creative")
		}
		return c.Creative.Validate()
	case "", KindJoin:
	default:
		return fmt.Errorf("adsv1: unknown campaign kind %q", c.Kind)
	}
	switch {
	case c.ChatID == 0:
		return fmt.Errorf("adsv1: campaign chat id is required")
	case strings.TrimSpace(c.Title) == "":
		return fmt.Errorf("adsv1: campaign title is required")
	}
	return nil
}

// AssetTON is the only asset campaigns are priced in.
const AssetTON = "TON"

// Campaign kinds.
const (
	KindJoin = "join"
	KindView = "view"
)

// MaxCreativeBytes bounds a view photo. NATS carries 1 MiB per message and the
// photo travels base64-encoded, so the limit sits under what fits.
const MaxCreativeBytes = 700 * 1024

// Creative is a view campaign's ad. PhotoSHA is the sha256 (hex) of the
// stored photo, "" for a text-only ad; the public URL is built from it.
type Creative struct {
	Text     string                    `json:"text"`
	Entities []sponsorv1.MessageEntity `json:"entities,omitempty"`
	PhotoSHA string                    `json:"photo_sha,omitempty"`
	Buttons  [][]sponsorv1.Button      `json:"buttons,omitempty"`
}

// Validate checks the text, buttons and entities the way a product will.
func (c Creative) Validate() error {
	if strings.TrimSpace(c.Text) == "" && c.PhotoSHA == "" {
		return fmt.Errorf("adsv1: a creative needs text or a photo")
	}
	return sponsorv1.Slot{Kind: sponsorv1.KindView, CampaignID: 1, Text: c.Text, Entities: c.Entities, Buttons: c.Buttons}.Validate()
}

// CreativeGet asks for a photo by its sha256.
type CreativeGet struct {
	Caller Caller `json:"caller"`
	SHA    string `json:"sha"`
}

// CreativeImage is the photo: JPEG or PNG, validated when stored.
type CreativeImage struct {
	ContentType string `json:"content_type"`
	Bytes       []byte `json:"bytes"`
}

// Campaign states.
const (
	StatePending   = "pending"
	StateActive    = "active"
	StatePaused    = "paused"
	StateRejected  = "rejected"
	StateExhausted = "exhausted"
	StateDeleted   = "deleted"
)

// Campaign readiness. Unchecked is the state before the first answer from the
// member service; it is treated like NeedsMemberBot.
const (
	ReadinessUnchecked = "unchecked"
	ReadinessCovered   = "covered"
	ReadinessNeeds     = "needs_member_bot"
)

// MemberBot is one pool bot the advertiser can add to their channel.
type MemberBot struct {
	Username      string `json:"username"`
	Chats         int    `json:"chats"`
	ChecksPerHour int    `json:"checks_per_hour"`
	AddURL        string `json:"add_url"`
}

// ReadinessRequest asks about one campaign. User set means the advertiser
// (must own it); empty means an operator. Recheck skips the one-minute cache.
type ReadinessRequest struct {
	Caller  Caller `json:"caller"`
	User    string `json:"user,omitempty"`
	ID      int64  `json:"id"`
	Recheck bool   `json:"recheck,omitempty"`
}

// Readiness is the answer: the state, and the least-loaded bots to add when
// the chat is not covered. Unavailable is set when the member service could
// not be asked: State is then the last known one, never a guess.
type Readiness struct {
	ID          int64       `json:"id"`
	State       string      `json:"state"`
	Bots        []MemberBot `json:"bots"`
	Unavailable bool        `json:"unavailable,omitempty"`
	CheckedAt   time.Time   `json:"checked_at,omitempty"`
}

// PoolBot is one member-bot as the operator sees it.
type PoolBot struct {
	Username      string `json:"username"`
	Chats         int    `json:"chats"`
	ChecksPerHour int    `json:"checks_per_hour"`
	Healthy       bool   `json:"healthy"`
}

// MemberPool is the operator's view of the member-bot pool. Unavailable is
// set when the member service did not answer.
type MemberPool struct {
	Bots        []PoolBot `json:"bots"`
	Unavailable bool      `json:"unavailable,omitempty"`
}

// CampaignList lists campaigns.
type CampaignList struct {
	Items []Campaign `json:"items"`
}

// SaveCampaign creates (ID 0) or updates one of the platform's own.
type SaveCampaign struct {
	Caller   Caller   `json:"caller"`
	Campaign Campaign `json:"campaign"`
}

// ForUser scopes a listing to one person.
type ForUser struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
}

// CoverageGap is one time no member-bot could see a campaign's chat.
type CoverageGap struct {
	ValidUntil time.Time `json:"valid_until"`
	DetectedAt time.Time `json:"detected_at"`
	Members    int       `json:"members"` // counted and inside at ValidUntil

	// ReturnedAt is set once a member-bot is back; Checked of ToCheck people
	// have been looked at again since.
	ReturnedAt *time.Time `json:"returned_at,omitempty"`
	Checked    int        `json:"checked,omitempty"`
	ToCheck    int        `json:"to_check,omitempty"`
}

// Values of Campaign.LinkState.
const (
	LinkStatePending      = "pending"
	LinkStateFailed       = "failed"
	LinkStateAwaitingTest = "awaiting_test"
)

// Values of Campaign.LinkSource.
const (
	LinkSourceSystem     = "system"
	LinkSourceAdvertiser = "advertiser"
)

// ValidAdvertiserLink reports whether url can be an advertiser's shared
// link: a private invite link. A public @username link admits without a
// join request, so it can never be attributed or proved, and is refused.
func ValidAdvertiserLink(url string) bool {
	return strings.HasPrefix(url, "https://t.me/+") || strings.HasPrefix(url, "https://t.me/joinchat/")
}

// SetCampaignLink registers a join campaign's shared link. JoinURL empty
// means the system makes one; otherwise it is the advertiser's own private
// join-request link, inactive until a real join request through it. User
// set means the advertiser (must own it); empty means an operator.
type SetCampaignLink struct {
	Caller  Caller `json:"caller"`
	User    string `json:"user,omitempty"`
	ID      int64  `json:"id"`
	JoinURL string `json:"join_url,omitempty"`
}

// Validate checks the registration.
func (r SetCampaignLink) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.ID <= 0:
		return fmt.Errorf("adsv1: campaign id is required")
	case r.JoinURL != "" && !ValidAdvertiserLink(r.JoinURL):
		return fmt.Errorf("adsv1: an advertiser link must be a private invite link (https://t.me/+…), not a public username link")
	}
	return nil
}

// CreateCampaign is an advertiser proposing their channel. Key makes it
// idempotent per user.
type CreateCampaign struct {
	Caller      Caller `json:"caller"`
	User        string `json:"user"`
	ChatID      int64  `json:"chat_id"`
	Title       string `json:"title"`
	JoinURL     string `json:"join_url"`
	PricePer100 Money  `json:"price_per_100"`
	Key         string `json:"key"`

	// Kind is KindJoin (default) or KindView. A view campaign has no chat:
	// ChatID and JoinURL stay empty and Creative carries the ad; Photo, when
	// set, is the raw JPEG or PNG (at most MaxCreativeBytes) that adsd
	// validates and stores, and Creative.PhotoSHA is filled in by it.
	Kind     string    `json:"kind,omitempty"`
	Creative *Creative `json:"creative,omitempty"`
	Photo    []byte    `json:"photo,omitempty"`

	// Publishers and PostHours: see Campaign.
	Publishers bool `json:"publishers,omitempty"`
	PostHours  int  `json:"post_hours,omitempty"`
}

// Validate checks the proposal.
func (r CreateCampaign) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("adsv1: user must be \"user:<telegram id>\"")
	case r.Key == "":
		return fmt.Errorf("adsv1: key is required")
	case r.PricePer100.Minor <= 0:
		return fmt.Errorf("adsv1: price per 100 must be positive")
	case len(r.Photo) > MaxCreativeBytes:
		return fmt.Errorf("adsv1: photo is larger than %d bytes", MaxCreativeBytes)
	case r.JoinURL != "" && !ValidAdvertiserLink(r.JoinURL):
		return fmt.Errorf("adsv1: an advertiser link must be a private invite link (https://t.me/+…), not a public username link")
	}
	// JoinURL, when given, is the advertiser's own shared join-request
	// link (LAW-ADS-LINK-01); empty lets the system make the campaign's
	// one link. Either way it is inactive until proved (advertiser) or
	// confirmed made as a join-request link (system).
	return Campaign{ChatID: r.ChatID, Title: r.Title, PricePer100: r.PricePer100, Kind: r.Kind, Creative: r.Creative, Publishers: r.Publishers, PostHours: r.PostHours}.Validate()
}

// FundCampaign moves money from the advertiser's wallet into the campaign's
// budget. Key makes it idempotent.
type FundCampaign struct {
	Caller Caller `json:"caller"`
	User   string `json:"user"`
	ID     int64  `json:"id"`
	Amount Money  `json:"amount"`
	Key    string `json:"key"`
}

// Validate checks the funding.
func (r FundCampaign) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("adsv1: user must be \"user:<telegram id>\"")
	case r.ID <= 0:
		return fmt.Errorf("adsv1: campaign id is required")
	case r.Key == "":
		return fmt.Errorf("adsv1: key is required")
	case r.Amount.Asset == "" || r.Amount.Minor <= 0:
		return fmt.Errorf("adsv1: amount must be a positive amount of a named asset")
	}
	return nil
}

// CampaignAction is pause/resume or delete by the advertiser (User set,
// must own it) or an operator (User empty).
type CampaignAction struct {
	Caller Caller `json:"caller"`
	User   string `json:"user,omitempty"`
	ID     int64  `json:"id"`
}

// DecideCampaign approves or rejects a pending campaign. Rejection refunds
// the budget.
type DecideCampaign struct {
	Caller  Caller `json:"caller"`
	ID      int64  `json:"id"`
	Approve bool   `json:"approve"`
	By      string `json:"by"`
	Note    string `json:"note"`
}

// ── settings: tiers and fee ────────────────────────────────────────────────

// Tier is one step of how a stay is paid: once a member has stayed at
// least MinStay, this share of the price is earned. Tiers are cumulative
// ceilings, not increments: the share of the longest tier reached applies.
type Tier struct {
	MinStaySeconds int64 `json:"min_stay_s"`
	ShareBps       int   `json:"share_bps"`
}

// Settings is the platform-wide pricing policy.
type Settings struct {
	// FeeBps is the platform's cut of every payout, in basis points.
	FeeBps int    `json:"fee_bps"`
	Tiers  []Tier `json:"tiers"`

	// FreeShareBps is how much of a member's worth a free-plan bot's renter
	// receives (before the fee); the platform keeps the rest as rent. A
	// paid bot receives all of it. 10000 pays free bots like paid ones.
	FreeShareBps int `json:"free_share_bps"`

	// HoldBelow is the trust score (0..100) under which a bot's daily
	// payout is held for an operator instead of paid. 0 never holds.
	HoldBelow int `json:"hold_below"`

	// Asset is the unit every campaign price and payout is in.
	Asset string `json:"asset"`

	// PublisherDailyCap is the most ad posts per chat per day (0 = the
	// service's default of 3); a chat's owner may lower it, never raise it.
	// GroupMinScore is the score a group needs after its measuring week to
	// become active (0 = the default of 50).
	PublisherDailyCap int `json:"publisher_daily_cap,omitempty"`
	GroupMinScore     int `json:"group_min_score,omitempty"`

	// PlatformButtons says which bots carry the platform's own membership
	// buttons: PlatformFree, PlatformAll or PlatformOff. Omitted on a save
	// means "leave as it is".
	PlatformButtons string `json:"platform_buttons,omitempty"`

	// FreeBots and PaidBots count the bots the setting reaches. Filled in
	// replies, ignored on a save.
	FreeBots int `json:"free_bots,omitempty"`
	PaidBots int `json:"paid_bots,omitempty"`
}

// The modes of Settings.PlatformButtons.
const (
	PlatformFree = "free" // free bots carry their own number; paid bots none
	PlatformAll  = "all"  // free bots carry their own number; paid bots at least one
	PlatformOff  = "off"  // no bot carries any
)

// Validate checks the policy is one that can be computed.
func (s Settings) Validate() error {
	switch {
	case s.FeeBps < 0 || s.FeeBps > 10000:
		return fmt.Errorf("adsv1: fee must be 0..10000 basis points")
	case s.FreeShareBps < 0 || s.FreeShareBps > 10000:
		return fmt.Errorf("adsv1: free share must be 0..10000 basis points")
	case s.HoldBelow < 0 || s.HoldBelow > 100:
		return fmt.Errorf("adsv1: hold_below must be a score 0..100")
	case len(s.Tiers) == 0:
		return fmt.Errorf("adsv1: at least one tier is required")
	case s.Asset == "":
		return fmt.Errorf("adsv1: asset is required")
	case s.PublisherDailyCap < 0 || s.PublisherDailyCap > publisherv1.MaxDailyCap:
		return fmt.Errorf("adsv1: publisher daily cap must be 0..%d", publisherv1.MaxDailyCap)
	case s.GroupMinScore < 0 || s.GroupMinScore > 100:
		return fmt.Errorf("adsv1: group min score must be 0..100")
	case s.PlatformButtons != "" && s.PlatformButtons != PlatformFree && s.PlatformButtons != PlatformAll && s.PlatformButtons != PlatformOff:
		return fmt.Errorf("adsv1: platform buttons must be free, all or off")
	}
	prevStay, prevShare := int64(-1), -1
	for i, t := range s.Tiers {
		switch {
		case t.MinStaySeconds < 0 || t.ShareBps < 0 || t.ShareBps > 10000:
			return fmt.Errorf("adsv1: tier %d out of range", i)
		case t.MinStaySeconds <= prevStay || t.ShareBps <= prevShare:
			return fmt.Errorf("adsv1: tiers must strictly increase in both stay and share")
		}
		prevStay, prevShare = t.MinStaySeconds, t.ShareBps
	}
	return nil
}

// SaveSettings replaces the policy.
type SaveSettings struct {
	Caller   Caller   `json:"caller"`
	Settings Settings `json:"settings"`
	// By is the operator ("user:<id>"), for the audit log.
	By string `json:"by,omitempty"`
}

// ── settlements: what was paid ─────────────────────────────────────────────

// Settlement is one day's payout to one renter for one bot.
type Settlement struct {
	ID       int64     `json:"id"`
	Day      string    `json:"day"` // YYYY-MM-DD, UTC
	Instance string    `json:"instance"`
	Owner    string    `json:"owner"` // user:<id>
	Members  int       `json:"members"`
	Gross    Money     `json:"gross"`
	Fee      Money     `json:"fee"`
	Net      Money     `json:"net"`
	State    string    `json:"state"` // pending, paid, held (for an operator), voided
	At       time.Time `json:"at"`

	// Score and Reasons are the bot's trust when the day was settled
	// (AD-07); Reasons are keys the hub translates.
	Score   int      `json:"score"`
	Reasons []string `json:"reasons,omitempty"`
}

// SettlementsRequest lists settlements, all or one bot's.
type SettlementsRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance,omitempty"`
	User     string `json:"user,omitempty"` // with Instance: only if this user owns it
	Limit    int    `json:"limit"`
}

// SettlementList lists settlements.
type SettlementList struct {
	Items []Settlement `json:"items"`
}

// SettleReply says what a pass did.
type SettleReply struct {
	Settlements int   `json:"settlements"`
	Held        int   `json:"held"` // opened but waiting for an operator (AD-07)
	PaidMinor   int64 `json:"paid_minor"`
	FeeMinor    int64 `json:"fee_minor"`
}

// SettlementAction is an operator releasing or voiding a held settlement.
type SettlementAction struct {
	Caller Caller `json:"caller"`
	ID     int64  `json:"id"`
}

// Stats is the operator's ads dashboard.
type Stats struct {
	Campaigns     int   `json:"campaigns"`
	Categories    int   `json:"categories"`
	Bots          int   `json:"bots"` // bots the platform has seats on
	Inside        int   `json:"inside"`
	JoinedToday   int   `json:"joined_today"`
	PaidTotal     Money `json:"paid_total"`
	FeeTotal      Money `json:"fee_total"`
	PendingPayout Money `json:"pending_payout"`
	Held          int   `json:"held"` // settlements waiting for an operator
}

// ── a renter's bot ─────────────────────────────────────────────────────────

// Instance is a bot as the ads service sees it: its category and what it
// has earned.
type Instance struct {
	Instance string `json:"instance"`
	Category string `json:"category"` // set by the operator (AD-03)
	RateBps  int    `json:"rate_bps"`

	// Free marks a free-plan bot; ShareBps is what its renter receives of a
	// member's worth (10000 on a paid bot).
	Free     bool `json:"free"`
	ShareBps int  `json:"share_bps"`

	// PlatformSlots is how many platform buttons the bot carries now, after
	// PlatformButtons (the current mode). An empty mode comes from a service
	// that does not report either, and PlatformSlots then means nothing.
	PlatformButtons string `json:"platform_buttons,omitempty"`
	PlatformSlots   int    `json:"platform_slots"`

	// Trust is the bot's score at the last settlement pass, with the
	// reasons (keys the hub translates); TrustLabel names it. Zero
	// TrustedAt means never scored. Operators only.
	Trust        int       `json:"trust,omitempty"`
	TrustLabel   string    `json:"trust_label,omitempty"`
	TrustReasons []string  `json:"trust_reasons,omitempty"`
	TrustedAt    time.Time `json:"trusted_at,omitempty"`

	Joined int `json:"joined"` // people it sent into sponsors' chats, ever
	Inside int `json:"inside"` // still there
	Views  int `json:"views"`  // unique view ads it showed that counted

	EarnedTotal Money `json:"earned_total"` // paid out so far, net
	Accrued     Money `json:"accrued"`      // earned since the last settlement, gross (an estimate)
}

// InstanceRequest asks about one bot. With User, only its owner gets an
// answer; an operator leaves it empty.
type InstanceRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	User     string `json:"user,omitempty"`
}

// SetCategory puts a bot in a category. The renter may (User set, must
// own it); an operator may for any bot.
type SetCategory struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
	Category string `json:"category"`
	User     string `json:"user,omitempty"`
}

// Validate checks the request.
func (r SetCategory) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Instance == "" || r.Category == "" {
		return fmt.Errorf("adsv1: instance and category are required")
	}
	return nil
}
