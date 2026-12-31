// Package productv1 is the contract a rentable product honours.
//
// A product is a thing a customer rents: a bot, a game server, a worker. It is
// built and released on its own, in its own repository, and creator never sees
// its code — creator sells an artifact reference and agentmanager runs it
// (CB-03). This package is what stands in for all the knowledge they do not
// have about each other.
//
// # What a product must not do
//
// These are the three that matter, and none of them can be enforced by a
// compiler. They are here because the first product to break one will not look
// like it is breaking anything.
//
//  1. A product never talks to the wallet. It does not read its renter's
//     balance, and it certainly does not charge them. Money belongs to creator
//     and the wallet; a rented bot that can move its own renter's funds is one
//     compromised image away from a very bad day.
//
//  2. A product does not decide its own lifetime. It does not check whether the
//     subscription is still valid, and it does not stop itself when it thinks
//     the term is up. Creator decides that and agentmanager acts on it. A
//     product that enforced its own expiry would need a creator client, a
//     clock it trusts, and a way to be wrong about both — and when it was
//     wrong, it would take a paying customer's service away.
//
//  3. A product does not name other products, other instances, or the platform's
//     internal services. It knows its own instance and its own renter. Anything
//     else it needs, it is given.
//
// What is left is small on purpose: be started, be observable, be stopped.
//
// # How a product is configured
//
// Through the environment. Not a config file, not a flag, not a call to a
// configuration service — because agentmanager starts a container, and the
// environment is the one channel that is there before the process is.
//
// Every product reads the same variable names. That is the point: agentmanager
// starts every product the same way and has no per-product special cases. A
// product that invented its own names would need one.
package productv1

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Environment variables agentmanager sets on every instance.
//
// They are all prefixed so that a product's own variables, and the ones a
// renter supplies, cannot collide with the platform's.
const (
	// EnvInstanceID is this instance's id, as creator minted it. It is stable
	// across restarts of the same instance and is what every log line and
	// health reply should carry.
	EnvInstanceID = "PRODUCT_INSTANCE_ID"

	// EnvProduct and EnvVersion say what is running. A product usually knows
	// its own name, but it is given them anyway so that a log line from a
	// misbuilt image says what it actually is rather than what it thinks.
	EnvProduct = "PRODUCT_ID"
	EnvVersion = "PRODUCT_VERSION"

	// EnvOwner is who rents this instance.
	EnvOwner = "PRODUCT_OWNER"

	// EnvSubscription is the subscription this instance serves. A product uses
	// it for logs and support, never to decide whether to keep running.
	EnvSubscription = "PRODUCT_SUBSCRIPTION"

	// EnvDataDir is the one directory whose contents survive a restart.
	// Anything written elsewhere is gone the next time the instance moves.
	EnvDataDir = "PRODUCT_DATA_DIR"

	// EnvHealthAddr is where the product serves its health endpoint.
	EnvHealthAddr = "PRODUCT_HEALTH_ADDR"

	// EnvSettings is the renter's own configuration, as JSON. Its shape is the
	// product's business; the platform carries it without reading it.
	EnvSettings = "PRODUCT_SETTINGS"

	// EnvPlatformKey is the platform's Ed25519 public key, hex-encoded.
	//
	// It is how a product tells a message from the platform apart from a
	// message from anyone else on the bus. NATS here has no per-subject
	// authorization (G-31): any process that can reach it can answer any
	// request. For most replies that is a nuisance; for a reply that tells a
	// bot which channel to send its users to, it is a takeover. So the
	// platform signs such replies, and the product checks the signature
	// against this key. A public key is safe to put in a rented image — it
	// verifies, it cannot forge.
	EnvPlatformKey = "PRODUCT_PLATFORM_KEY"

	// EnvNATSURL is where the platform's bus is. Not prefixed PRODUCT_ because
	// it is the same variable every platform service reads, and a product
	// that talks to the platform at all talks to it here.
	EnvNATSURL = "NATS_URL"

	// EnvRedisURL is the shared Redis (in this platform, Dragonfly), as a
	// redis:// URL with credentials. Every product connects: state that must
	// outlive a process or be seen by another replica lives there, never in
	// memory (G-21). A product keys everything under its own instance id;
	// the server is shared, the keyspace is not.
	EnvRedisURL = "REDIS_URL"

	// EnvAdminAddr is where a product serves its web settings pages, for the
	// panel hub to proxy to (panel/v1). Internal network only: the product
	// authenticates each request by the hub's signed token, and nothing else
	// should be able to reach this port at all. Optional; a product with no
	// web settings leaves it unset.
	EnvAdminAddr = "PRODUCT_ADMIN_ADDR"

	// EnvPanelURL is the hub's public base, e.g. https://panel.example.com,
	// so a product can tell its admins where their settings live. Optional.
	EnvPanelURL = "PRODUCT_PANEL_URL"

	// EnvPublicAddr is where a product serves its PUBLIC web surface — a
	// Mini App, a download page, the target of the links it hands out — for
	// the platform's edge to proxy to (edge DESIGN §۴). It is a different
	// port from EnvAdminAddr on purpose: the edge is never allowed to reach
	// the admin pages, and the cleanest way to make that true is that it
	// only ever knows this one. Optional; a product with no public surface
	// leaves it unset.
	EnvPublicAddr = "PRODUCT_PUBLIC_ADDR"

	// EnvOutgoingURL is the proxy an instance on the restricted network must
	// use for every address outside the platform, with the instance's own
	// credential in it. Unset: the instance connects directly.
	EnvOutgoingURL = "PRODUCT_OUTGOING_URL"

	// EnvOutgoingAllowPrivateCIDRs is a comma-separated CIDR list the host
	// alone may set to let direct outgoing connections reach otherwise
	// forbidden private destinations (a test panel on loopback). Empty, the
	// default, forbids every non-public destination. It never comes from a
	// database, a panel or a customer setting.
	EnvOutgoingAllowPrivateCIDRs = "PRODUCT_OUTGOING_ALLOW_PRIVATE_CIDRS"

	// EnvTelegramProxyURL is the proxy such an instance reaches Telegram
	// through. It allows the Telegram API host and nothing else.
	EnvTelegramProxyURL = "PRODUCT_TELEGRAM_PROXY_URL"

	// EnvPublicURL is this instance's canonical public base, e.g.
	// https://vpn.customer.com or https://k3x9.examplebots.com: the
	// customer's own domain once it is active, the platform's default
	// subdomain otherwise. Every link a product generates is built from this
	// and nothing else — not from the Host of a request, which differs
	// between the names an instance answers on (edge DESIGN §۸). When it
	// changes the platform restarts the instance with the new value; older
	// names keep reaching the same instance, so links already handed out do
	// not break. Optional; set only for products with EnvPublicAddr.
	EnvPublicURL = "PRODUCT_PUBLIC_URL"

	// EnvPlatformSlots is how many membership buttons on this instance belong
	// to the platform: the ad slots the platform sells (or, on a free plan,
	// the one it keeps for its main sponsor). The platform decides the number
	// per instance — two on one bot, one on another — and the renter cannot
	// remove them from their lock list; they can only add their own beside
	// them. The ads service fills them (sponsor/v1); this variable is the
	// count, so a product shows them even before the ads service has spoken.
	// Absent means zero: a paid plan with no platform buttons.
	EnvPlatformSlots = "PRODUCT_PLATFORM_SLOTS"

	// EnvFree marks an instance on a free plan ("1"). A free instance always
	// has at least one platform slot — the main sponsor — whatever
	// EnvPlatformSlots says; that is the price of free.
	EnvFree = "PRODUCT_FREE"
)

// HealthPath is where every product answers a health probe.
//
// HTTP rather than a NATS subject, because a product must be observable by
// something that has not been told it exists yet — a container runtime probing
// a port needs no service discovery, and a crash loop is visible before the
// product has managed to connect to anything.
const HealthPath = "/healthz"

// Exit codes a product uses, so that agentmanager can tell apart the failures
// that will fix themselves from the ones that will not.
//
// This distinction is the whole reason these are here. A product that is
// misconfigured and one that crashed both exit non-zero, and restarting the
// first one forever burns a slot on the fleet and fills a log with the same
// line until someone notices. Saying which it was costs one constant.
const (
	// ExitOK — asked to stop, and stopped.
	ExitOK = 0

	// ExitFailure — something went wrong that may not go wrong again.
	// Restarting is reasonable.
	ExitFailure = 1

	// ExitConfigInvalid — the configuration this instance was given cannot
	// work: a missing variable, settings that do not parse, a token the
	// product cannot use. Restarting changes nothing, and agentmanager should
	// stop trying and report it. The value is sysexits.h's EX_CONFIG, so that
	// it means the same thing to anything else that looks at it.
	ExitConfigInvalid = 78

	// ExitUnsupported — this build cannot serve this instance at all: the
	// settings ask for a feature this version does not have. Also final.
	// sysexits.h's EX_UNAVAILABLE.
	ExitUnsupported = 69
)

// Owner is whoever rents an instance, in the platform's "kind:id" spelling.
//
// It is a string, and a product should treat it as opaque. It is given so the
// product knows whose data it is holding and whose name to put on a message —
// not so it can look anyone up. A product that parsed this to find a telegram
// id and then acted on it directly would be reaching around the platform, and
// would break the first time a renter is something other than a telegram user.
type Owner string

func (o Owner) String() string { return string(o) }

// Instance is everything a product is told about itself.
type Instance struct {
	InstanceID   string
	Product      string
	Version      string
	Owner        Owner
	Subscription string
	DataDir      string
	HealthAddr   string

	// Settings is the renter's configuration, carried but never read by the
	// platform. It is raw JSON so that adding a field to a product's settings
	// is a change in that product alone.
	Settings json.RawMessage

	// PlatformKey verifies anything the platform signs. Optional: a product
	// that consumes no signed replies can run without it, and one that does
	// refuses those replies rather than trusting them unsigned.
	PlatformKey ed25519.PublicKey

	// NATSURL is the bus, or "" for a product that does not use it.
	NATSURL string

	// RedisURL is the shared Redis/Dragonfly, or "" when not configured.
	// Products that need it treat "" as ExitConfigInvalid.
	RedisURL string

	// AdminAddr and PanelURL are for the web settings panel; "" when unset.
	AdminAddr string
	PanelURL  string

	// PublicAddr and PublicURL are for the public web surface; "" when unset.
	PublicAddr string
	PublicURL  string

	// PlatformSlots is how many membership buttons the platform owns on this
	// instance (see EnvPlatformSlots). Free is whether the plan is free; a
	// free instance's PlatformSlots is never below one.
	PlatformSlots int
	Free          bool
}

// FromEnv reads the instance this process is serving.
//
// A product calls this first, and exits with ExitConfigInvalid if it returns an
// error. Failing at once and saying why is the whole contract here: a product
// that starts anyway and discovers the missing piece on its first request has
// turned a configuration mistake into a customer-facing one.
func FromEnv() (Instance, error) {
	i := Instance{
		InstanceID:   os.Getenv(EnvInstanceID),
		Product:      os.Getenv(EnvProduct),
		Version:      os.Getenv(EnvVersion),
		Owner:        Owner(os.Getenv(EnvOwner)),
		Subscription: os.Getenv(EnvSubscription),
		DataDir:      os.Getenv(EnvDataDir),
		HealthAddr:   os.Getenv(EnvHealthAddr),
		NATSURL:      os.Getenv(EnvNATSURL),
		RedisURL:     os.Getenv(EnvRedisURL),
		AdminAddr:    os.Getenv(EnvAdminAddr),
		PanelURL:     strings.TrimRight(os.Getenv(EnvPanelURL), "/"),
		PublicAddr:   os.Getenv(EnvPublicAddr),
		PublicURL:    strings.TrimRight(os.Getenv(EnvPublicURL), "/"),
		Free:         os.Getenv(EnvFree) == "1",
	}
	if raw := strings.TrimSpace(os.Getenv(EnvPlatformSlots)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 10 {
			return Instance{}, fmt.Errorf("productv1: %s must be a number from 0 to 10", EnvPlatformSlots)
		}
		i.PlatformSlots = n
	}
	if i.Free && i.PlatformSlots < 1 {
		i.PlatformSlots = 1
	}
	if raw := os.Getenv(EnvSettings); raw != "" {
		if !json.Valid([]byte(raw)) {
			return Instance{}, fmt.Errorf("productv1: %s is not valid JSON", EnvSettings)
		}
		i.Settings = json.RawMessage(raw)
	}
	if raw := os.Getenv(EnvPlatformKey); raw != "" {
		key, err := ParsePlatformKey(raw)
		if err != nil {
			return Instance{}, err
		}
		i.PlatformKey = key
	}
	if err := i.Validate(); err != nil {
		return Instance{}, err
	}
	return i, nil
}

// Validate checks the instance is one a product can actually serve.
//
// HealthAddr is required along with the rest. A product with nowhere to report
// its health is a product nothing can tell apart from a hung one, and the
// fleet's whole notion of a healthy instance rests on being able to ask.
func (i Instance) Validate() error {
	missing := make([]string, 0, 6)
	for _, f := range []struct {
		name  string
		value string
	}{
		{EnvInstanceID, i.InstanceID},
		{EnvProduct, i.Product},
		{EnvVersion, i.Version},
		{EnvOwner, string(i.Owner)},
		{EnvSubscription, i.Subscription},
		{EnvDataDir, i.DataDir},
		{EnvHealthAddr, i.HealthAddr},
	} {
		if strings.TrimSpace(f.value) == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		// Every missing variable at once, not the first one. A product that
		// reports them one per restart takes six restarts to configure.
		return fmt.Errorf("productv1: not set: %s", strings.Join(missing, ", "))
	}
	return nil
}

// ParsePlatformKey decodes a hex Ed25519 public key.
//
// A key of the wrong length is refused rather than padded or truncated: a
// verifier holding a mangled key rejects everything, and a product that
// rejects every sponsored reply is a product quietly earning nothing.
func ParsePlatformKey(hexKey string) (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return nil, fmt.Errorf("productv1: %s is not hex: %w", EnvPlatformKey, err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("productv1: %s is %d bytes, an Ed25519 public key is %d",
			EnvPlatformKey, len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// UnmarshalSettings decodes the renter's configuration into v.
//
// It refuses unknown fields. A renter who misspells a setting should be told,
// not silently served with the default — the setting they thought they changed
// is usually the reason they are looking at this screen at all.
func (i Instance) UnmarshalSettings(v any) error {
	if len(i.Settings) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(i.Settings)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("productv1: settings: %w", err)
	}
	return nil
}

// Describe is the one line a product logs at startup, and the one an operator
// greps for when a customer says their bot is down.
//
// It carries no settings: a renter's configuration routinely holds their own
// tokens and keys, and a startup line is the most-copied text in any incident
// (G-35).
func (i Instance) Describe() string {
	return fmt.Sprintf("%s/%s instance=%s owner=%s subscription=%s",
		i.Product, i.Version, i.InstanceID, i.Owner, i.Subscription)
}

// ── stopping ───────────────────────────────────────────────────────────────

// StopSignal is what agentmanager sends to ask a product to stop: SIGTERM.
//
// Named here rather than left to each product's judgement so that "stop" means
// one thing across the fleet.
const StopSignal = "SIGTERM"

// StopGrace is how long a product has to finish what it is doing after being
// asked to stop, before it is killed.
//
// A product that needs longer than this for routine shutdown is a product that
// will eventually be killed mid-write. If it has work that cannot be
// interrupted, that work belongs in something restartable, not in a longer
// grace period.
const StopGraceSeconds = 20

// Lifecycle reports the sequence a product goes through, in order.
//
// It is a function returning a string rather than a comment because a product
// author reading the types above would not learn any of this, and because it is
// worth being able to print it.
func Lifecycle() string {
	return strings.Join([]string{
		"1. agentmanager starts the container with the PRODUCT_* variables set.",
		"2. The product calls FromEnv. On error it exits ExitConfigInvalid at once.",
		"3. It serves " + HealthPath + " on " + EnvHealthAddr + " as soon as it can —",
		"   before it has finished starting, reporting down until it has. A port",
		"   that is not listening is indistinguishable from a hung process.",
		"4. It works, writing anything that must survive under " + EnvDataDir + ".",
		"5. On " + StopSignal + " it stops taking new work, finishes what is in hand",
		"   within " + fmt.Sprint(StopGraceSeconds) + "s, and exits ExitOK.",
	}, "\n")
}

// Two consequences of the above are easy to miss, and both bite in production.
//
// A product may be started again on the same DataDir after a crash, so startup
// has to tolerate its own half-finished state.
//
// And a product may be started on an *empty* DataDir for an instance that
// already existed, because an instance can be rebuilt on another machine. An
// empty directory therefore means "set yourself up", never "this is a new
// customer" — a product that sent a welcome message on an empty directory would
// send it again every time the fleet moved the instance.
