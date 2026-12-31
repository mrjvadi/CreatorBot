// Package sponsorv1 is how a rented product learns which chats the platform
// wants its users to join.
//
// A product on a free plan carries a sponsored slot: a channel the platform's
// ads system has sold a "lock" for, shown to the product's users as one more
// chat to join before they get what they came for. The product does not know
// it is on a free plan, does not know what the lock cost, and does not decide
// what goes in the slot. It asks "what should I show?" and shows the answer.
//
// # Why the answer is signed
//
// NATS here has no per-subject authorization (G-31): any process on the bus
// can answer a request. For most replies that is a nuisance. For this one it
// is a takeover — a forged answer would point every free product's users at an
// attacker's channel, and the platform's own member-bot would pay out for the
// joins. So the ads service signs its answer with the platform's Ed25519 key,
// and the product refuses anything the key does not verify. Until NATS gets
// real authorization, this signature is the only thing standing between "can
// reach the bus" and "can redirect every free bot".
//
// The signature covers the instance the answer is for and when it expires, so
// an answer for one instance cannot be replayed to another, and an old answer
// cannot be replayed forever.
//
// # Two kinds of slot, one wire shape
//
// A product may carry slots the platform owns (a free plan's price) and slots
// the renter has put up for sale through the same ads system (the renter's
// income). To the user they are the same button. To the product they are the
// same too: it shows what it is told and never learns who is paid for what.
// The Sold flag exists only so the renter's admin panel can show which of
// their slots are earning. Money never passes through the product (UP-01):
// the ads system credits the renter's wallet directly.
//
// # How a join is credited to the right bot
//
// A shared-link slot (SharedLink, LAW-ADS-LINK-01) carries the campaign's one
// private join-request link, the same for every instance and user. The
// product must not show that URL directly: the button is a callback, the
// click is reported as a JoinIntent, and only then is the URL shown. The
// member-bot approves the resulting chat_join_request only when ads matched
// it to that intent. A legacy slot without SharedLink still carries a
// per-instance link, credited by the link name as before. Either way a
// product shows the URL it was given, never a public @username link.
package sponsorv1

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Subjects.
const (
	// SubjSlots — query. A product asks for its sponsored chats.
	// producer: any product · consumer: ads · timeout: 3s · retry: safe
	SubjSlots = "svc.v1.sponsor.slots"

	// SubjQueue is the ads service's queue group.
	SubjQueue = "sponsor-workers"
)

// MaxOfferedSlots bounds how many slots a renter can put up for sale. A
// Telegram keyboard with more join buttons than this is one nobody reads.
const MaxOfferedSlots = 10

// SlotsRequest asks what an instance should show.
type SlotsRequest struct {
	// Instance is the product instance asking, as productv1.EnvInstanceID.
	Instance string `json:"instance"`

	// Product is what kind of product it is, so the ads service can decide
	// whether this product type carries sponsored slots at all.
	Product string `json:"product"`

	// OfferedSlots is how many of the renter's own slots are for sale. The
	// renter sets it in their admin panel; the product repeats it on every
	// request so the ads service always has the current number and needs no
	// state of its own about what each instance offers. Zero means the
	// renter is not selling.
	OfferedSlots int `json:"offered_slots"`
}

// Validate checks the request.
func (r SlotsRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Instance) == "":
		return fmt.Errorf("sponsorv1: instance is required")
	case strings.TrimSpace(r.Product) == "":
		return fmt.Errorf("sponsorv1: product is required")
	case r.OfferedSlots < 0:
		return fmt.Errorf("sponsorv1: offered slots cannot be negative")
	case r.OfferedSlots > MaxOfferedSlots:
		return fmt.Errorf("sponsorv1: %d offered slots is more than the %d a keyboard can carry", r.OfferedSlots, MaxOfferedSlots)
	}
	return nil
}

// Slot is one chat the product's users must join.
type Slot struct {
	// ChatID is the Telegram chat, for the membership check.
	ChatID int64 `json:"chat_id"`

	// JoinURL is the invite link. For a SharedLink slot it is the campaign's
	// one shared join-request link, shown only after the click intent is
	// recorded; otherwise it is a legacy per-instance link.
	JoinURL string `json:"join_url"`

	// SharedLink marks a LAW-ADS-LINK-01 slot: CampaignID names the campaign
	// and the button must record a JoinIntent on click before showing JoinURL.
	SharedLink bool `json:"shared_link,omitempty"`

	// Title is what the button says.
	Title string `json:"title"`

	// Sold is true when this slot is the renter's, put up for sale, and they
	// earn from it; false when it is the platform's. Shown in the renter's
	// admin panel and nowhere else — the user sees one kind of button.
	Sold bool `json:"sold,omitempty"`

	// Main marks the platform's main sponsor: the one slot every free
	// instance carries. Shown to the renter as such; the user sees one kind
	// of button.
	Main bool `json:"main,omitempty"`

	// PassIfUnverifiable says a platform lock must never stall a customer's
	// bot: when the product cannot learn whether the user is in this chat
	// (the member service is down, slow, or answers "cannot check"), the user
	// passes this lock instead of being held at it. The product then reports
	// nothing for that check, so no join is ever paid for on a guess. Covered
	// by the signature like every other field, so only the platform sets it.
	PassIfUnverifiable bool `json:"pass_if_unverifiable,omitempty"`

	// Kind is "" for a join slot (everything above) or KindView for a view
	// slot: an ad the product shows once, before the files, and reports with
	// SubjView. A view slot has no chat to join; the fields below carry it.
	// All covered by the signature; empty fields leave the signed bytes of a
	// join slot exactly as they were.
	Kind string `json:"kind,omitempty"`

	// CampaignID names the campaign: a view campaign (per-user "already
	// shown" memory and ViewEvent) or a SharedLink join campaign.
	CampaignID int64 `json:"campaign_id,omitempty"`

	// Text is the ad's message or photo caption; Entities format it.
	Text     string          `json:"text,omitempty"`
	Entities []MessageEntity `json:"entities,omitempty"`

	// PhotoURL, when set, is sent with sendPhoto(URL): https only.
	PhotoURL string `json:"photo_url,omitempty"`

	// Buttons are rows of URL buttons under the ad.
	Buttons [][]Button `json:"buttons,omitempty"`
}

// Validate checks a slot is showable.
func (s Slot) Validate() error {
	if s.Kind == KindView {
		return s.validateView()
	}
	switch {
	case s.Kind != "":
		return fmt.Errorf("sponsorv1: unknown slot kind %q", s.Kind)
	case s.ChatID == 0:
		return fmt.Errorf("sponsorv1: slot has no chat id")
	case !strings.HasPrefix(s.JoinURL, "https://t.me/") && !strings.HasPrefix(s.JoinURL, "tg://"):
		// A button that opens anything else is a phishing button.
		return fmt.Errorf("sponsorv1: join url %q is not a Telegram link", s.JoinURL)
	case strings.TrimSpace(s.Title) == "":
		return fmt.Errorf("sponsorv1: slot has no title")
	case s.SharedLink && s.CampaignID <= 0:
		return fmt.Errorf("sponsorv1: shared-link slot has no campaign")
	}
	return nil
}

// Slots is what the ads service decided, and what the signature covers.
//
// It is a struct with no maps so that its JSON encoding is deterministic:
// the signer marshals it, the verifier marshals what it received, and the
// bytes must be identical.
type Slots struct {
	// Instance the answer is for. A verifier compares it with its own id;
	// an answer for someone else does not verify, however good the signature.
	Instance string `json:"instance"`

	// ExpiresAt is how long this answer may be used. A product keeps asking
	// and replaces its cached answer as new ones arrive; when the ads service
	// is unreachable it keeps the last one until this passes, and then shows
	// nothing rather than something stale.
	ExpiresAt time.Time `json:"expires_at"`

	// Slots to show. Empty means this instance carries no sponsored chats —
	// which is what a paid plan looks like from here.
	Slots []Slot `json:"slots"`

	// PlatformSlots is how many of the instance's buttons the platform owns
	// (productv1.EnvPlatformSlots, as the ads service knows it). It may be
	// larger than the number of platform slots in Slots: an unsold platform
	// slot is still the platform's, and the renter's panel shows it as
	// reserved rather than letting the renter fill it.
	PlatformSlots int `json:"platform_slots,omitempty"`
}

// Validate checks the slots.
func (s Slots) Validate() error {
	if strings.TrimSpace(s.Instance) == "" {
		return fmt.Errorf("sponsorv1: slots carry no instance")
	}
	if s.ExpiresAt.IsZero() {
		return fmt.Errorf("sponsorv1: slots carry no expiry")
	}
	for _, sl := range s.Slots {
		if err := sl.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// SlotsReply is the signed answer.
type SlotsReply struct {
	Slots     Slots  `json:"slots"`
	Signature []byte `json:"signature"`
}

// canonical is the exact bytes that are signed.
func canonical(s Slots) ([]byte, error) {
	// Times are normalised to UTC so the same instant always encodes the
	// same way; a signer in one zone and a verifier in another would
	// otherwise produce different bytes for one moment.
	s.ExpiresAt = s.ExpiresAt.UTC().Truncate(time.Second)
	return json.Marshal(s)
}

// Sign produces a reply the platform's key stands behind.
func Sign(key ed25519.PrivateKey, s Slots) (SlotsReply, error) {
	if err := s.Validate(); err != nil {
		return SlotsReply{}, err
	}
	msg, err := canonical(s)
	if err != nil {
		return SlotsReply{}, fmt.Errorf("sponsorv1: encode: %w", err)
	}
	s.ExpiresAt = s.ExpiresAt.UTC().Truncate(time.Second)
	return SlotsReply{Slots: s, Signature: ed25519.Sign(key, msg)}, nil
}

// Verify checks a reply is from the platform, for this instance, and not
// expired. It returns the slots to show.
//
// Every check here is a way an answer could be wrong even with a valid
// signature: signed for someone else, signed long ago, or signed by nobody.
func Verify(key ed25519.PublicKey, reply SlotsReply, instance string, now time.Time) (Slots, error) {
	switch {
	case len(key) != ed25519.PublicKeySize:
		return Slots{}, fmt.Errorf("sponsorv1: no platform key to verify with")
	case len(reply.Signature) != ed25519.SignatureSize:
		return Slots{}, fmt.Errorf("sponsorv1: reply is not signed")
	}
	if err := reply.Slots.Validate(); err != nil {
		return Slots{}, err
	}
	msg, err := canonical(reply.Slots)
	if err != nil {
		return Slots{}, fmt.Errorf("sponsorv1: encode: %w", err)
	}
	if !ed25519.Verify(key, msg, reply.Signature) {
		return Slots{}, fmt.Errorf("sponsorv1: signature does not verify: this answer is not from the platform")
	}
	if reply.Slots.Instance != instance {
		return Slots{}, fmt.Errorf("sponsorv1: answer is for instance %q, not %q", reply.Slots.Instance, instance)
	}
	if !now.Before(reply.Slots.ExpiresAt) {
		return Slots{}, fmt.Errorf("sponsorv1: answer expired at %s", reply.Slots.ExpiresAt.Format(time.RFC3339))
	}
	return reply.Slots, nil
}

// ── what a lock did ────────────────────────────────────────────────────────

// SubjMembership is where a product reports what a membership check found
// (publish, no reply). The ads service turns these into who joined a
// sponsor's chat through which bot and how long they stayed — which is what
// a renter is paid for. Products publish best-effort: a lost event costs at
// most one check's worth of accuracy, never a user's file.
const SubjMembership = "evt.v1.sponsor.membership"

// MembershipEvent is one check's result. The user is the Telegram id, as
// the product holds nothing else about the person.
type MembershipEvent struct {
	Instance string    `json:"instance"`
	ChatID   int64     `json:"chat_id"`
	UserID   int64     `json:"user_id"`
	Member   bool      `json:"member"`
	At       time.Time `json:"at"`
}

// Validate checks the event names everything.
func (e MembershipEvent) Validate() error {
	switch {
	case strings.TrimSpace(e.Instance) == "":
		return fmt.Errorf("sponsorv1: membership: instance is required")
	case e.ChatID == 0 || e.UserID == 0:
		return fmt.Errorf("sponsorv1: membership: chat and user are required")
	case e.At.IsZero():
		return fmt.Errorf("sponsorv1: membership: at is required")
	}
	return nil
}
