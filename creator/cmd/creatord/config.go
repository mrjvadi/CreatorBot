package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/creator/internal/domains"
)

// config is everything creatord reads from the environment (G-60).
type config struct {
	PostgresDSN string
	NATSURL     string

	// ServiceHMACSecret is the platform's master secret: creator derives its
	// own key to call the wallet and the agents, and checks callers' keys
	// with the same one.
	ServiceHMACSecret string

	// ServiceID is what creator calls itself to other services.
	ServiceID string

	// Operators are the service ids allowed on svc.v1.creator.admin.*.
	Operators []string

	// SettingsKey is the 32-byte key renters' settings are sealed with
	// (base64). Without it a purchase that carries settings is refused.
	SettingsKey []byte

	// Revenue is the wallet party captured purchases go to; Treasury is the
	// party approved top-ups are paid from.
	Revenue  string
	Treasury string

	// Placement defaults. A version's MemoryMB and a plan's Region override these
	// when set; these apply to products that set neither.
	Region   string
	MemoryMB int64

	// Loop cadence.
	SweepEvery     time.Duration
	ReconcileEvery time.Duration
	StuckAfter     time.Duration
	MaxSilence     time.Duration

	// Version upgrades (internal/rollout). RolloutEvery 0 turns the runner
	// off (rollouts are still recorded and can be paused or aborted).
	RolloutEvery        time.Duration // ROLLOUT_EVERY, default 3s
	RolloutItemResend   time.Duration // ROLLOUT_ITEM_RESEND, default 30s: re-send a command nobody reported on
	RolloutItemDeadline time.Duration // ROLLOUT_ITEM_DEADLINE, default 10m: fail an item nobody reported on
	RolloutJobResend    time.Duration // ROLLOUT_JOB_RESEND, default 30s
	RolloutJobDeadline  time.Duration // ROLLOUT_JOB_DEADLINE, default 20m
	// UpgradeNoticeEvery is how often customers are told their bot was
	// updated (needs CREATOR_BOT_TOKEN); 0 = off.
	UpgradeNoticeEvery time.Duration // UPGRADE_NOTICE_INTERVAL, default 30s (also paces "a new version is out" notices)

	// Automatic bug fixes. OperatorUsers (OPERATOR_USER_IDS, telegram ids) own
	// the bots a fix is tried on first, and are told when one fails.
	FixEvery      time.Duration // FIX_CATCHUP_EVERY, default 30s
	FixBatch      int           // FIX_BATCH_SIZE, default 5
	OperatorUsers []string      // "user:<telegram id>"

	// VersionChangesPerDay is how many times an owner may change the release
	// of one bot in 24 hours (UPGRADE-CHOICE.md R7).
	VersionChangesPerDay int // VERSION_CHANGES_PER_DAY, default 5

	// «تعویض ربات» (internal/tokenswap): how often the runner passes over the
	// changes in flight (0 = off: no change would start or end), how many
	// times one bot may change token in 24 hours.
	TokenSwapEvery     time.Duration // TOKEN_SWAP_EVERY, default 3s
	TokenChangesPerDay int           // TOKEN_CHANGES_PER_DAY, default 3

	HealthAddr string
	Instance   string

	// Custom domains and the edge (edge/DESIGN.md). BotsDomain switches the
	// whole feature: empty means no default subdomains, no custom domains and
	// no PublicURL.
	BotsDomain string // BOTS_DOMAIN, a registered domain separate from the panel's
	// EDGE_IMAGE and EDGE_ACME_EMAIL seed the edge settings the first time.
	EdgeImage, ACMEEmail string
	// DOMAIN_PRODUCTS: the slugs of the products with a subscription page.
	DomainProducts domains.Products
	// Requests out (edge/SPEC-FLEET.md). OutgoingKey is a secret.
	OutgoingKey        []byte   // OUTGOING_KEY, shared with edged
	OutgoingProxyURL   string   // OUTGOING_PROXY_URL
	TelegramProxyURL   string   // TELEGRAM_PROXY_URL
	OutgoingProducts   []string // OUTGOING_PRODUCTS
	OutgoingMinVersion string   // OUTGOING_MIN_VERSION, the first release that knows the proxies
	EdgeTarget         string   // EDGE_TARGET, the CNAME customers point at (default edge.<BOTS_DOMAIN>)
	EdgeIPs            []string // EDGE_IPS, the A/AAAA addresses an apex may use
	PanelDomain        string   // PANEL_DOMAIN, optional; customer hosts may not be under it

	// DNSResolvers are the "host:port" servers every check asks; all reachable
	// ones must agree. Empty means the system resolver.
	DNSResolvers []string

	DomainRecheck        time.Duration // how often an active domain is re-confirmed
	DomainPendingRecheck time.Duration // how often a pending/verified/dangling one is tried
	DanglingGrace        time.Duration // dangling this long is removed
	DomainPendingTTL     time.Duration // pending/verified this long is removed
	DomainsPerInstance   int           // custom domains per instance

	// EdgeServices may call svc.v1.creator.edge.*; nobody else can.
	EdgeServices []string

	// DomainSalt keys the default-subdomain slugs. Treat it as a secret and do
	// not change it: a slug is derived from it when a purchase is provisioned
	// and again when it completes, and the two must agree.
	DomainSalt []byte

	// Expiry notices (internal/notify): sent with creatorbot's token, send
	// only. Off when CreatorBotToken is empty or the interval is 0.
	CreatorBotToken    string        // CREATOR_BOT_TOKEN
	CreatorBotUsername string        // CREATOR_BOT_USERNAME, for the button; empty hides it
	ExpiryNoticeEvery  time.Duration // EXPIRY_NOTICE_INTERVAL, default 1h, 0 = off
	// Top-up notices (credited / rejected) go out with TOPUP_NOTICE_BOT_TOKEN
	// (walletbot's token, send only); unset falls back to CREATOR_BOT_TOKEN.
	// The button opens walletbot; WALLET_BOT_USERNAME empty hides it.
	TopupNoticeBotToken string        // TOPUP_NOTICE_BOT_TOKEN, optional
	TopupNoticeEvery    time.Duration // TOPUP_NOTICE_INTERVAL, default 15s, 0 = off
	WalletBotUsername   string        // WALLET_BOT_USERNAME
	TelegramAPI         string        // TELEGRAM_API_URL, tests only; empty is api.telegram.org
	AutoRenewActive     bool          // AUTO_RENEWAL_ENABLED: notices may promise automatic renewal

	// Ton is the automatic deposit watcher (wallet/TONWATCH.md); off when
	// TON_DEPOSIT_ADDRESS is empty.
	Ton tonConfig
}

func loadConfig() (config, error) {
	c := config{
		PostgresDSN:       os.Getenv("POSTGRES_DSN"),
		NATSURL:           envOr("NATS_URL", "nats://127.0.0.1:4222"),
		ServiceHMACSecret: os.Getenv("SERVICE_HMAC_SECRET"),
		ServiceID:         envOr("SERVICE_ID", "creator"),
		Revenue:           envOr("REVENUE_ACCOUNT", "system:revenue"),
		Treasury:          envOr("TREASURY_ACCOUNT", "system:treasury"),
		Region:            os.Getenv("PLACEMENT_REGION"),
		HealthAddr:        envOr("HEALTH_ADDR", ":8088"),
		Instance:          os.Getenv("INSTANCE_ID"),
	}
	if c.PostgresDSN == "" {
		return config{}, fmt.Errorf("config: POSTGRES_DSN is required")
	}
	for _, s := range strings.Split(envOr("OPERATOR_SERVICES", "panel,ads"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.Operators = append(c.Operators, s)
		}
	}
	if k := os.Getenv("SETTINGS_KEY"); k != "" {
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(b) != 32 {
			return config{}, fmt.Errorf("config: SETTINGS_KEY must be 32 bytes, base64")
		}
		c.SettingsKey = b
	}
	var err error
	if c.MemoryMB, err = envInt("PLACEMENT_MEMORY_MB", 256); err != nil {
		return config{}, err
	}
	if c.SweepEvery, err = envDur("SWEEP_EVERY", 5*time.Second); err != nil {
		return config{}, err
	}
	if c.ReconcileEvery, err = envDur("RECONCILE_EVERY", time.Minute); err != nil {
		return config{}, err
	}
	if c.StuckAfter, err = envDur("STUCK_AFTER", 15*time.Minute); err != nil {
		return config{}, err
	}
	if c.MaxSilence, err = envDur("MAX_SILENCE", time.Minute); err != nil {
		return config{}, err
	}
	if c.RolloutEvery, err = envDurZero("ROLLOUT_EVERY", 3*time.Second); err != nil {
		return config{}, err
	}
	if c.RolloutItemResend, err = envDur("ROLLOUT_ITEM_RESEND", 30*time.Second); err != nil {
		return config{}, err
	}
	if c.RolloutItemDeadline, err = envDur("ROLLOUT_ITEM_DEADLINE", 10*time.Minute); err != nil {
		return config{}, err
	}
	if c.RolloutJobResend, err = envDur("ROLLOUT_JOB_RESEND", 30*time.Second); err != nil {
		return config{}, err
	}
	if c.RolloutJobDeadline, err = envDur("ROLLOUT_JOB_DEADLINE", 20*time.Minute); err != nil {
		return config{}, err
	}
	if c.UpgradeNoticeEvery, err = envDurZero("UPGRADE_NOTICE_INTERVAL", 30*time.Second); err != nil {
		return config{}, err
	}
	if c.FixEvery, err = envDur("FIX_CATCHUP_EVERY", 30*time.Second); err != nil {
		return config{}, err
	}
	batch, err := envInt("FIX_BATCH_SIZE", 5)
	if err != nil || batch < 1 || batch > 50 {
		return config{}, fmt.Errorf("config: FIX_BATCH_SIZE must be an integer from 1 to 50")
	}
	c.FixBatch = int(batch)
	if c.OperatorUsers, err = operatorUsers(getenv("OPERATOR_USER_IDS")); err != nil {
		return config{}, err
	}
	n, err := envInt("VERSION_CHANGES_PER_DAY", 5)
	if err != nil || n < 1 || n > 1000 {
		return config{}, fmt.Errorf("config: VERSION_CHANGES_PER_DAY must be an integer from 1 to 1000")
	}
	c.VersionChangesPerDay = int(n)
	if c.TokenSwapEvery, err = envDurZero("TOKEN_SWAP_EVERY", 3*time.Second); err != nil {
		return config{}, err
	}
	tn, err := envInt("TOKEN_CHANGES_PER_DAY", 3)
	if err != nil || tn < 1 || tn > 100 {
		return config{}, fmt.Errorf("config: TOKEN_CHANGES_PER_DAY must be an integer from 1 to 100")
	}
	c.TokenChangesPerDay = int(tn)
	c.CreatorBotToken = strings.TrimSpace(os.Getenv("CREATOR_BOT_TOKEN"))
	c.TopupNoticeBotToken = strings.TrimSpace(os.Getenv("TOPUP_NOTICE_BOT_TOKEN"))
	c.CreatorBotUsername = strings.TrimPrefix(strings.TrimSpace(os.Getenv("CREATOR_BOT_USERNAME")), "@")
	c.AutoRenewActive = os.Getenv("AUTO_RENEWAL_ENABLED") == "true"
	if c.ExpiryNoticeEvery, err = envDurZero("EXPIRY_NOTICE_INTERVAL", time.Hour); err != nil {
		return config{}, err
	}
	if c.TopupNoticeEvery, err = envDurZero("TOPUP_NOTICE_INTERVAL", 15*time.Second); err != nil {
		return config{}, err
	}
	c.TelegramAPI = strings.TrimSpace(os.Getenv("TELEGRAM_API_URL"))
	c.WalletBotUsername = strings.TrimPrefix(strings.TrimSpace(os.Getenv("WALLET_BOT_USERNAME")), "@")
	if err := loadDomainConfig(&c); err != nil {
		return config{}, err
	}
	if c.Ton, err = loadTonConfig(); err != nil {
		return config{}, err
	}
	if c.Instance == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return config{}, fmt.Errorf("config: generate instance id: %w", err)
		}
		c.Instance = "creator-" + hex.EncodeToString(b[:])
	}
	return c, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int64) (int64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("config: %s must be a non-negative integer", key)
	}
	return n, nil
}

func envDur(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration", key)
	}
	return d, nil
}

// loadDomainConfig reads the custom-domain settings and refuses combinations
// that would put customer content next to the panel.
func loadDomainConfig(c *config) error {
	c.BotsDomain = normDomain(os.Getenv("BOTS_DOMAIN"))
	c.DomainProducts = splitList(envOr("DOMAIN_PRODUCTS", "vpn"))
	c.PanelDomain = normDomain(os.Getenv("PANEL_DOMAIN"))
	c.EdgeTarget = normDomain(os.Getenv("EDGE_TARGET"))
	c.EdgeIPs = splitList(os.Getenv("EDGE_IPS"))
	c.DNSResolvers = splitList(os.Getenv("DNS_RESOLVERS"))
	c.EdgeServices = splitList(envOr("EDGE_SERVICES", "edge"))
	if err := loadOutgoingConfig(c); err != nil {
		return err
	}

	var err error
	if c.DomainRecheck, err = envDur("DOMAIN_RECHECK", 6*time.Hour); err != nil {
		return err
	}
	if c.DomainPendingRecheck, err = envDur("DOMAIN_PENDING_RECHECK", 10*time.Minute); err != nil {
		return err
	}
	if c.DanglingGrace, err = envDur("DANGLING_GRACE", 72*time.Hour); err != nil {
		return err
	}
	if c.DomainPendingTTL, err = envDur("DOMAIN_PENDING_TTL", 7*24*time.Hour); err != nil {
		return err
	}
	n, err := envInt("DOMAINS_PER_INSTANCE", 3)
	if err != nil {
		return err
	}
	c.DomainsPerInstance = int(n)

	// The slugs of default hosts are keyed by this, whether the domain comes
	// from here or is set later on the operator's page.
	switch salt := os.Getenv("DOMAIN_SALT"); {
	case salt != "":
		c.DomainSalt = []byte(salt)
	case c.ServiceHMACSecret != "":
		mac := hmac.New(sha256.New, []byte(c.ServiceHMACSecret))
		mac.Write([]byte("creator.domain-salt.v1"))
		c.DomainSalt = mac.Sum(nil)
	}
	c.EdgeImage = os.Getenv("EDGE_IMAGE")
	c.ACMEEmail = os.Getenv("EDGE_ACME_EMAIL")

	if c.BotsDomain == "" {
		return nil // off until the operator switches it on; nothing below applies
	}
	if c.DomainSalt == nil {
		return fmt.Errorf("config: BOTS_DOMAIN is set but neither DOMAIN_SALT nor SERVICE_HMAC_SECRET is: default subdomains would be guessable")
	}
	if !strings.Contains(c.BotsDomain, ".") || strings.Contains(c.BotsDomain, "*") {
		return fmt.Errorf("config: BOTS_DOMAIN must be a registered domain such as examplebots.com")
	}
	if c.EdgeTarget == "" {
		c.EdgeTarget = "edge." + c.BotsDomain
	}
	if c.PanelDomain != "" && sameOrUnder(c.BotsDomain, c.PanelDomain) {
		return fmt.Errorf("config: BOTS_DOMAIN %q must not be PANEL_DOMAIN %q or under/over it: customer content must not share cookies with the panel", c.BotsDomain, c.PanelDomain)
	}
	return nil
}

func normDomain(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), "."))
}

// sameOrUnder reports whether either name equals or sits under the other.
func sameOrUnder(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func getenv(key string) string { return os.Getenv(key) }

// envDurZero is envDur that also accepts 0 (no wait).
func envDurZero(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("config: %s must be a duration, 0 or more", key)
	}
	return d, nil
}

// operatorUsers turns a list of telegram ids into user names.
func operatorUsers(list string) ([]string, error) {
	var out []string
	for _, p := range splitList(list) {
		if id, err := strconv.ParseInt(p, 10, 64); err != nil || id <= 0 {
			return nil, fmt.Errorf("config: OPERATOR_USER_IDS must be telegram ids separated by commas")
		}
		out = append(out, "user:"+p)
	}
	return out, nil
}

// loadOutgoingConfig reads what sending bots' requests out through the edges
// needs. Without OUTGOING_KEY the switch cannot be turned on.
func loadOutgoingConfig(c *config) error {
	c.OutgoingKey = []byte(os.Getenv("OUTGOING_KEY"))
	if len(c.OutgoingKey) > 0 && len(c.OutgoingKey) < 32 {
		return fmt.Errorf("config: OUTGOING_KEY must be at least 32 characters")
	}
	c.OutgoingProxyURL = envOr("OUTGOING_PROXY_URL", "http://cb-edged:8094")
	c.TelegramProxyURL = envOr("TELEGRAM_PROXY_URL", "http://cb-tgproxy:8095")
	c.OutgoingProducts = splitList(envOr("OUTGOING_PRODUCTS", "vpn"))
	c.OutgoingMinVersion = strings.TrimSpace(os.Getenv("OUTGOING_MIN_VERSION"))
	return nil
}
