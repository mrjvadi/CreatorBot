// Package domains is the hosts an instance answers on: the default subdomain
// every instance gets, and the custom domains a customer proves and points at
// the edge (edge DESIGN §5-§8).
//
// The package is the policy and the state machine; storage, DNS and the agent
// are behind small interfaces declared here by the consumer, so every rule can
// be tested without a database, a resolver or a broker.
//
// # The shape of the rules
//
//   - A custom host is added `pending` with a token the customer publishes at
//     _platform-verify.<host>. The TXT is what proves ownership; nobody gets a
//     host they cannot publish a record for.
//   - `verified` means the TXT was seen, `active` means the CNAME (or A) points
//     at the edge as well. Only an active host is served and may get a
//     certificate.
//   - An active host whose DNS stops pointing here becomes `dangling`: no new
//     certificates, but it still routes, so links already in the wild keep
//     working while the customer fixes DNS. After a grace it is removed.
//   - The canonical host of an instance is the one the owner chose as the
//     main address (domain.main) while it is active, else its default. A new or
//     newly activated domain never becomes canonical by itself. The moment the
//     canonical host changes, the agent is told the new public URL
//     (reconfigure).
//   - How many custom domains an instance may add is its plan's MaxDomains
//     (DOMAINS_PER_INSTANCE when the plan says nothing). Lowering a plan's
//     limit never removes domains already there; it only blocks new ones.
package domains

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Kinds and states. The words are the wire's (creator/v1).
const (
	KindDefault = "default"
	KindCustom  = "custom"

	StatePending  = "pending"
	StateVerified = "verified"
	StateActive   = "active"
	StateDangling = "dangling"
	StateRemoved  = "removed"
)

// Domain is one row of instance_domains.
type Domain struct {
	Host      string
	Instance  string
	Kind      string
	State     string
	TXTValue  string
	Canonical bool

	// Preferred is the owner's choice of main address (at most one per
	// instance; the default host when they never chose). Canonical follows it
	// while it is active.
	Preferred bool

	// Failure is "<reason code>: <detail>" or empty.
	Failure string

	CheckedAt     time.Time
	ConfirmedAt   time.Time
	VerifiedAt    time.Time
	ActivatedAt   time.Time
	DanglingSince time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Errors the store speaks in.
var (
	ErrNotFound = errors.New("domains: not found")
	ErrTaken    = errors.New("domains: the host is already in use")
	ErrLimit    = errors.New("domains: the instance has as many custom domains as it may")
	// ErrPlanNoDomains: the instance's plan allows no custom domains at all.
	ErrPlanNoDomains = errors.New("domains: the instance's plan has no custom domains")
	// ErrNotActive: the host is not in state active (it cannot be the main one).
	ErrNotActive = errors.New("domains: the host is not active")
)

// Refusal reasons: creator's own stable words, passed to the caller as the
// fault's reason.
const (
	ReasonDisabled        = "domains_disabled"
	ReasonNoWebPage       = "no_web_page"
	ReasonInvalidHost     = "invalid_host"
	ReasonNotAllowed      = "host_not_allowed"
	ReasonTaken           = "host_taken"
	ReasonAlreadyAdded    = "already_added"
	ReasonLimit           = "domain_limit"
	ReasonPlanNoDomains   = "plan_no_domains"
	ReasonNotActive       = "not_active"
	ReasonDefaultKept     = "default_not_removable"
	ReasonUnknownHost     = "unknown_host"
	ReasonNotEditableHere = "not_a_custom_domain"
)

// Refusal is a request creator will not carry out, with a reason a caller can
// classify and a message a person can read.
type Refusal struct {
	Reason  string
	Message string
	// NotFound marks a refusal that is really "there is no such host".
	NotFound bool
}

func (r *Refusal) Error() string { return r.Reason + ": " + r.Message }

func refuse(reason, format string, args ...any) *Refusal {
	return &Refusal{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// Failure reason codes written into Domain.Failure as "<code>: <detail>". They
// are machine-ish on purpose: the console words them in the customer's
// language.
const (
	FailTXTMissing   = "txt_missing"        // no TXT record carries the token
	FailNotPointing  = "not_pointing_here"  // CNAME/A does not lead to the edge
	FailDisagree     = "resolvers_disagree" // the resolvers gave different answers
	FailProxied      = "cloudflare_proxied" // Cloudflare's proxy is on for the record
	FailDNSDown      = "dns_unreachable"    // no resolver answered
	FailNeverProved  = "never_verified"     // pending/verified for too long
	FailDanglingLong = "dangling_expired"   // DNS stayed wrong past the grace
	FailInstanceGone = "instance_removed"   // the instance it belonged to ended
)

// Failure formats a failure column.
func Failure(code, detail string) string {
	if detail == "" {
		return code
	}
	return code + ": " + detail
}

// ── the slug ───────────────────────────────────────────────────────────────

// slugEncoding is lowercase base32 (a-z, 2-7).
var slugEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// SlugLen is how many characters a default subdomain's slug has: 50 bits.
const SlugLen = 10

// Slug derives an instance's default-subdomain label from its purchase id.
//
// Deterministic on purpose: the provision request carries the public URL and a
// resumed saga must send a byte-identical request, so the host cannot be drawn
// at random when the purchase completes. It is an HMAC under a secret salt
// rather than a hash of the id, because a purchase id is not secret and the
// slug is: the default hosts live under a wildcard certificate precisely so
// that nobody can enumerate instances from certificate-transparency logs, and
// a guessable slug would hand that enumeration back.
//
// The label starts with a letter: a leading digit is legal DNS but trips some
// validators and every "looks like an IP" heuristic.
func Slug(salt []byte, purchaseID string) string {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte("creator.default-domain.v1\x00" + purchaseID))
	s := slugEncoding.EncodeToString(mac.Sum(nil))[:SlugLen]
	if c := s[0]; c >= '2' && c <= '7' {
		s = string(rune('a'+(c-'2'))) + s[1:] // 2..7 -> a..f
	}
	return s
}

// DefaultHost is <slug>.<botsDomain>.
func DefaultHost(salt []byte, purchaseID, botsDomain string) string {
	return Slug(salt, purchaseID) + "." + botsDomain
}

// PublicURL is the https base for a host, or "" for none.
func PublicURL(host string) string {
	if host == "" {
		return ""
	}
	return "https://" + host
}

var tokenEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewToken returns "pv1-" and 26 random base32 characters (130 bits).
func NewToken() (string, error) {
	var b [17]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("domains: token: %w", err)
	}
	return "pv1-" + tokenEncoding.EncodeToString(b[:])[:26], nil
}

// ── host policy ────────────────────────────────────────────────────────────

// Policy is what a customer's host may not be.
type Policy struct {
	// Zones are platform names: a customer host may be neither equal to nor
	// under any of them (the bots domain, the panel's domain, the edge target).
	Zones []string
}

// reservedTLDs are names that never resolve on the public internet.
var reservedTLDs = map[string]bool{
	"localhost": true, "local": true, "internal": true, "invalid": true,
	"test": true, "example": true, "onion": true, "lan": true, "home": true, "arpa": true,
}

// Normalize turns what a customer typed into the one spelling creator stores
// and compares: lowercase, one trailing dot removed. Non-ASCII is refused, not
// converted; the customer supplies punycode (xn--).
func Normalize(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return "", refuse(ReasonInvalidHost, "the domain is empty")
	}
	for i := 0; i < len(h); i++ {
		if h[i] >= 0x80 {
			return "", refuse(ReasonInvalidHost,
				"the domain has non-ASCII letters; give its punycode form (xn--...) instead")
		}
	}
	return h, nil
}

// Check applies the policy to a normalized host.
func (p Policy) Check(host string) error {
	if len(host) > 253 {
		return refuse(ReasonInvalidHost, "the domain is longer than 253 characters")
	}
	if strings.Contains(host, "*") {
		return refuse(ReasonNotAllowed, "wildcard domains are not accepted; add each name separately")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return refuse(ReasonNotAllowed, "an IP address is not a domain name")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return refuse(ReasonInvalidHost, "give a full domain name such as www.example.com")
	}
	for i, l := range labels {
		if l == "" || len(l) > 63 {
			return refuse(ReasonInvalidHost, "each part of the domain must be 1 to 63 characters")
		}
		if l[0] == '-' || l[len(l)-1] == '-' {
			return refuse(ReasonInvalidHost, "a part of the domain starts or ends with a hyphen")
		}
		for j := 0; j < len(l); j++ {
			c := l[j]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return refuse(ReasonInvalidHost, "the domain may only use letters, digits, dots and hyphens")
			}
		}
		if len(l) >= 4 && l[2] == '-' && l[3] == '-' && !strings.HasPrefix(l, "xn--") {
			return refuse(ReasonInvalidHost, "a part of the domain has hyphens in the 3rd and 4th place")
		}
		if i == len(labels)-1 && allDigits(l) {
			return refuse(ReasonInvalidHost, "the last part of a domain cannot be only digits")
		}
	}
	if reservedTLDs[labels[len(labels)-1]] {
		return refuse(ReasonNotAllowed, "this name can never be reached from the internet")
	}
	for _, z := range p.Zones {
		if z != "" && (host == z || strings.HasSuffix(host, "."+z)) {
			return refuse(ReasonNotAllowed, "names under %s belong to the platform", z)
		}
	}
	return nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// ── what a check found, and what to do about it ────────────────────────────

// Findings is what DNS said about a host, after all resolvers have spoken.
type Findings struct {
	// TXTOK: every reachable resolver sees the token at _platform-verify.<host>.
	TXTOK bool
	// Points: every reachable resolver sends the host to the edge.
	Points bool

	// Inconclusive: nothing may be concluded, either because no resolver
	// answered or because the answers differed. A check that is inconclusive
	// never moves a domain up or down; it only records why.
	Inconclusive bool

	// Code and Detail say why the host is not (yet) fully right: ownership
	// first, pointing second.
	Code   string
	Detail string

	// Proxied: the host does not lead here because Cloudflare's proxy is on.
	Proxied bool

	// PointDetail says why the host does not point at the edge, whatever the
	// TXT says. An active host is judged on pointing alone, so its failure
	// text must not be about a TXT record nobody needs any more.
	PointDetail string
}

// pointing is the failure of a host that does not lead to the edge.
func (f Findings) pointing() string {
	d := f.PointDetail
	if d == "" {
		d = f.Detail
	}
	return Failure(f.pointingCode(), d)
}

func (f Findings) pointingCode() string {
	if f.Proxied {
		return FailProxied
	}
	return FailNotPointing
}

// Limits are the time rules of the lifecycle.
type Limits struct {
	// DanglingGrace is how long a dangling host may stay so before removal.
	DanglingGrace time.Duration
	// PendingTTL is how long a host may sit unproved or unpointed.
	PendingTTL time.Duration
}

// Update is the change a check makes to a row. State is the new state;
// the Set* fields stamp the check's time on the matching column.
type Update struct {
	State   string
	Failure string

	// Confirmed: DNS was conclusively right for the new state; stamps
	// confirmed_at.
	Confirmed    bool
	SetVerified  bool
	SetActivated bool
	// SetDangling stamps dangling_since; the store clears the mark whenever
	// the new state is not dangling, and keeps it while it stays dangling.
	SetDangling bool
}

// Decide is the lifecycle: given a custom domain and what DNS says at now, the
// update to make. Pure.
func Decide(d Domain, f Findings, now time.Time, lim Limits) Update {
	u := Update{State: d.State}

	// Age alone ends a host that was never completed, whatever DNS says today.
	if (d.State == StatePending || d.State == StateVerified) && lim.PendingTTL > 0 &&
		!d.CreatedAt.IsZero() && now.Sub(d.CreatedAt) > lim.PendingTTL {
		u.State = StateRemoved
		u.Failure = Failure(FailNeverProved, "the domain was not set up in time")
		return u
	}

	if f.Inconclusive {
		u.Failure = Failure(f.Code, f.Detail)
		return u
	}

	switch d.State {
	case StatePending:
		switch {
		case f.TXTOK && f.Points:
			u.State, u.Confirmed, u.SetVerified, u.SetActivated = StateActive, true, true, true
		case f.TXTOK:
			u.State, u.SetVerified = StateVerified, true
			u.Failure = Failure(f.Code, f.Detail)
		default:
			u.Failure = Failure(f.Code, f.Detail)
		}

	case StateVerified:
		switch {
		case !f.TXTOK:
			// Ownership is no longer shown: back to the start.
			u.State = StatePending
			u.Failure = Failure(f.Code, f.Detail)
		case f.Points:
			u.State, u.Confirmed, u.SetActivated = StateActive, true, true
		default:
			u.Failure = Failure(f.Code, f.Detail)
		}

	case StateActive:
		// Once active, only the pointing matters: the TXT proved ownership at
		// verification, and customers delete it afterwards.
		if f.Points {
			u.Confirmed = true
		} else {
			u.State, u.SetDangling = StateDangling, true
			u.Failure = f.pointing()
		}

	case StateDangling:
		switch {
		case f.Points:
			u.State, u.Confirmed, u.SetActivated = StateActive, true, true
		case lim.DanglingGrace > 0 && !d.DanglingSince.IsZero() && now.Sub(d.DanglingSince) > lim.DanglingGrace:
			u.State = StateRemoved
			u.Failure = Failure(FailDanglingLong, "the DNS did not point here for too long")
		default:
			u.Failure = f.pointing()
		}
	}
	return u
}
