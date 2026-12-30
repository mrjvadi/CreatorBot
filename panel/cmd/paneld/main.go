// Command paneld is the panel hub: the one public door to every rented
// product's settings. See internal/hub.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/panel/internal/baseprog"
	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/directory"
	"github.com/mrjvadi/panel/internal/hub"
	"github.com/mrjvadi/panel/internal/hubbot"
	"github.com/mrjvadi/panel/internal/loginlink"
	"github.com/mrjvadi/panel/internal/session"
	"github.com/mrjvadi/panel/internal/telegram"
	"github.com/nats-io/nats.go"
)

var version = "dev"

func main() {
	pubkey := flag.Bool("pubkey", false, "print the platform public key derived from PLATFORM_PRIVATE_KEY, as PRODUCT_PLATFORM_KEY wants it, and exit")
	flag.Parse()
	if *pubkey {
		seed, err := hex.DecodeString(os.Getenv("PLATFORM_PRIVATE_KEY"))
		if err != nil || len(seed) != ed25519.SeedSize {
			fmt.Fprintf(os.Stderr, "PLATFORM_PRIVATE_KEY must be %d hex-encoded bytes\n", ed25519.SeedSize)
			os.Exit(2)
		}
		fmt.Println(hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)))
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("paneld stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	sessions, err := session.New(cfg.sessionSecret, strings.HasPrefix(cfg.publicURL, "https://"))
	if err != nil {
		return err
	}
	// The directory is creator (production) or a JSON file (development).
	// With NATS configured the console is on; without it the hub is only a
	// proxy over the file.
	hc := hub.Config{PublicURL: cfg.publicURL, BotToken: cfg.botToken, BotUsername: cfg.botUsername, Key: cfg.key, Admins: cfg.admins, TonDepositAddress: cfg.tonAddress, WalletBotUsername: cfg.walletBot, CreatorBotUsername: cfg.creatorBot, AdsBotUsername: cfg.adsBot, TGAccountOwners: cfg.tgOwners, UserPanelOperators: cfg.userPanelOperators, RefundAdmins: cfg.refundAdmins}
	if authURL := strings.TrimSpace(os.Getenv("PANEL_AUTH_REDIS_URL")); authURL != "" {
		u, err := url.Parse(cfg.publicURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || cfg.creatorBot == "" {
			return fmt.Errorf("config: panel authentication requires an HTTPS origin in PUBLIC_URL and CREATOR_BOT_USERNAME")
		}
		authStore, err := redisx.Open(context.Background(), authURL, "panel-auth")
		if err != nil {
			return err
		}
		defer authStore.Close()
		hc.PanelAuth = authStore
	}
	if adminURL := strings.TrimSpace(os.Getenv("BASEPROG_ADMIN_URL")); adminURL != "" {
		u, err := url.Parse(adminURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return fmt.Errorf("config: BASEPROG_ADMIN_URL must be an HTTPS URL without user info")
		}
		hc.BaseProgAdminURL = u.String()
	}
	if bus := strings.TrimSpace(os.Getenv("BASEPROG_NATS_URL")); bus != "" {
		opts := []nats.Option{nats.Name("paneld-baseprog-discovery"), nats.CustomInboxPrefix("_INBOX.paneld_baseprog"), nats.Timeout(time.Second), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1)}
		if creds := strings.TrimSpace(os.Getenv("BASEPROG_NATS_CREDS")); creds != "" {
			opts = append(opts, nats.UserCredentials(creds))
		}
		conn, err := nats.Connect(bus, opts...)
		if err != nil {
			return fmt.Errorf("connect baseProg discovery: %w", err)
		}
		defer conn.Close()
		hc.BaseProgDiscovery = func(ctx context.Context) ([]baseprog.Service, error) {
			return baseprog.Discover(ctx, conn)
		}
		// The same connection carries the customer API and the service keys:
		// one gateway, which only ever asks for allowlisted subjects.
		hc.BaseProg = baseprog.NewGateway(conn, hc.BaseProgDiscovery)
	}
	if hc.BaseProg == nil {
		hc.BaseProg = baseprog.NewGateway(nil, hc.BaseProgDiscovery)
	}
	var keyStore baseprog.KeyStore
	if ks, ok := hc.PanelAuth.(baseprog.KeyStore); ok {
		keyStore = ks
	}
	hc.ServiceKeys = baseprog.NewResolver(hc.BaseProg, keyStore)
	// Before the keys are served: the service switches live in the same Redis.
	if db, ok := hc.PanelAuth.(baseprog.Storage); ok {
		hc.ServiceKeys.UseStore(db)
	}
	if hc.PlatformBotsURL, err = serviceURL("PLATFORMBOTS_ADMIN_URL"); err != nil {
		return err
	}
	if hc.AgentURL, err = serviceURL("NILAGENT_ADMIN_URL"); err != nil {
		return err
	}
	if api := strings.TrimSpace(os.Getenv("PANEL_API_BASE_URL")); api != "" {
		u, err := url.Parse(api)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("config: PANEL_API_BASE_URL must be an HTTPS URL without user info or query")
		}
		hc.PublicAPIBase = strings.TrimRight(u.String(), "/")
	}
	var dir directory.Directory
	var login *bottoken.Follower // nil: the environment's login bot only
	if cfg.natsURL != "" {
		conn, err := natsx.Connect(cfg.natsURL, "paneld/"+version, log, natsx.WithEnvAuth())
		if err != nil {
			return err
		}
		defer conn.Close()
		c, err := console.New(conn, cfg.serviceID, servicekey.Derive(cfg.hmacSecret, cfg.serviceID))
		if err != nil {
			return err
		}
		hc.Console = c
		hc.Ads = c
		hc.Creatives = hub.CreativesFrom(c)
		// Bots ask the panel for service-key values ({{currency.bitcoin}} in a text).
		if err := baseprog.ServeKeys(conn, hc.ServiceKeys); err != nil {
			return fmt.Errorf("serve service keys: %w", err)
		}
		hc.Telegram = telegram.New(cfg.telegramAPI)
		if login, err = followLogin(cfg, conn, &hc, log); err != nil {
			return err
		}
		dir = directory.FromCreator(c)
		log.Info("console", "creator", "nats", "service_id", cfg.serviceID, "admins", len(cfg.admins), "tg_owners", len(cfg.tgOwners))
	} else {
		f, err := directory.NewFile(cfg.directoryFile)
		if err != nil {
			return err
		}
		dir = f
		log.Warn("no NATS_URL: the console is off and bots come from DIRECTORY_FILE")
	}
	var poller *hubbot.Poller
	if cfg.botPoll {
		links, err := loginlink.New(cfg.sessionSecret, cfg.linkTTL, 0, time.Now)
		if err != nil {
			return err
		}
		opts := []tg.Option{}
		if cfg.telegramAPI != "" {
			opts = append(opts, tg.WithBase(cfg.telegramAPI))
		}
		bot, err := tg.New(cfg.botToken, opts...)
		if err != nil {
			return err
		}
		hc.Links = links
		poller = &hubbot.Poller{Bot: bot, Links: links, PublicURL: cfg.publicURL, Log: log}
	}
	h, err := hub.New(hc, sessions, dir, time.Now, log)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	watchLogin(ctx, login, poller, log)
	if poller != nil {
		log.Info("hub bot polling for login links", "ttl", cfg.linkTTL)
	}
	srv := &http.Server{Addr: cfg.listen, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	ln, err := listen(cfg.listen, os.Getenv("RESTRICTED_SUBNET"))
	if err != nil {
		return err
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("listen", "err", err)
			stop()
		}
	}()
	log.Info("paneld listening", "addr", cfg.listen, "public", cfg.publicURL, "version", version)

	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// serviceURL reads a platform service's address from env; unset is nil.
func serviceURL(env string) (*url.URL, error) {
	raw := strings.TrimSpace(os.Getenv(env))
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("config: %s must be an http(s) URL without user info", env)
	}
	return u, nil
}

type config struct {
	listen        string
	publicURL     string
	botToken      string
	botUsername   string
	key           ed25519.PrivateKey
	sessionSecret []byte
	directoryFile string

	natsURL     string
	serviceID   string
	hmacSecret  string
	admins      []int64
	telegramAPI string

	botPoll bool          // HUB_BOT_POLL: this replica polls the hub bot (only ONE may)
	linkTTL time.Duration // LOGIN_LINK_TTL

	userPanelOperators []int64
	refundAdmins       []int64 // PANEL_REFUND_ADMINS: who may refund; empty = nobody
	tgOwners           []int64 // TG_ACCOUNTS_OWNERS: who may manage Telegram user accounts; empty = feature off

	tonAddress string // TON_DEPOSIT_ADDRESS: where top-ups are sent; empty turns the flow off

	// Public usernames of the three bots the app links to; empty = no link.
	walletBot, creatorBot, adsBot string
}

// loadConfig reads the environment. Every secret is required and none has a
// default: a hub that started with a guessable session secret would be a hub
// anyone could log into as anyone.
func loadConfig() (config, error) {
	c := config{
		listen:        envOr("LISTEN_ADDR", ":8090"),
		publicURL:     strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"),
		botToken:      os.Getenv("HUB_BOT_TOKEN"),
		botUsername:   strings.TrimPrefix(os.Getenv("HUB_BOT_USERNAME"), "@"),
		directoryFile: os.Getenv("DIRECTORY_FILE"),
		natsURL:       os.Getenv("NATS_URL"),
		serviceID:     envOr("SERVICE_ID", "panel"),
		hmacSecret:    os.Getenv("SERVICE_HMAC_SECRET"),
		telegramAPI:   os.Getenv("TELEGRAM_API_URL"),
	}
	for env, dst := range map[string]*string{"WALLET_BOT_USERNAME": &c.walletBot, "CREATOR_BOT_USERNAME": &c.creatorBot, "ADS_BOT_USERNAME": &c.adsBot} {
		v := strings.TrimPrefix(strings.TrimSpace(os.Getenv(env)), "@")
		if v != "" && !botUsernameRE.MatchString(v) {
			return config{}, fmt.Errorf("config: %s does not look like a bot username", env)
		}
		*dst = v
	}
	c.botPoll = os.Getenv("HUB_BOT_POLL") == "true"
	c.tonAddress = strings.TrimSpace(os.Getenv("TON_DEPOSIT_ADDRESS"))
	if c.tonAddress != "" && !tonAddressRE.MatchString(c.tonAddress) {
		return config{}, fmt.Errorf("config: TON_DEPOSIT_ADDRESS does not look like a TON address")
	}
	c.linkTTL = loginlink.DefaultTTL
	if v := os.Getenv("LOGIN_LINK_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 30*time.Second || d > time.Hour {
			return config{}, fmt.Errorf("config: LOGIN_LINK_TTL must be a duration between 30s and 1h")
		}
		c.linkTTL = d
	}
	for _, s := range strings.Split(os.Getenv("PLATFORM_ADMINS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil || id <= 0 {
				return config{}, fmt.Errorf("config: PLATFORM_ADMINS: %q is not a telegram id", s)
			}
			c.admins = append(c.admins, id)
		}
	}
	for _, s := range strings.Split(os.Getenv("USER_PANEL_OPERATORS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil || !slices.Contains(c.admins, id) {
				return config{}, fmt.Errorf("config: USER_PANEL_OPERATORS: %q must be in PLATFORM_ADMINS", s)
			}
			c.userPanelOperators = append(c.userPanelOperators, id)
		}
	}
	for _, s := range strings.Split(os.Getenv("PANEL_REFUND_ADMINS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil || !slices.Contains(c.admins, id) {
				return config{}, fmt.Errorf("config: PANEL_REFUND_ADMINS: %q must be in PLATFORM_ADMINS", s)
			}
			c.refundAdmins = append(c.refundAdmins, id)
		}
	}
	for _, s := range strings.Split(os.Getenv("TG_ACCOUNTS_OWNERS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil || id <= 0 {
				return config{}, fmt.Errorf("config: TG_ACCOUNTS_OWNERS: %q is not a telegram id", s)
			}
			if !slices.Contains(c.admins, id) {
				return config{}, fmt.Errorf("config: TG_ACCOUNTS_OWNERS: %d must also be in PLATFORM_ADMINS", id)
			}
			c.tgOwners = append(c.tgOwners, id)
		}
	}
	required := map[string]string{
		"PUBLIC_URL": c.publicURL, "HUB_BOT_TOKEN": c.botToken, "HUB_BOT_USERNAME": c.botUsername,
		"PLATFORM_PRIVATE_KEY": os.Getenv("PLATFORM_PRIVATE_KEY"), "SESSION_SECRET": os.Getenv("SESSION_SECRET"),
	}
	if c.natsURL != "" {
		required["SERVICE_HMAC_SECRET"] = c.hmacSecret
	} else {
		required["DIRECTORY_FILE (or NATS_URL)"] = c.directoryFile
	}
	var missing []string
	for name, v := range required {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("config: not set: %s", strings.Join(missing, ", "))
	}

	// The private key is the 32-byte seed, hex. The public half — what every
	// product holds as PRODUCT_PLATFORM_KEY — is derived from it; the two
	// cannot drift.
	seed, err := hex.DecodeString(os.Getenv("PLATFORM_PRIVATE_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return config{}, fmt.Errorf("config: PLATFORM_PRIVATE_KEY must be %d hex-encoded bytes", ed25519.SeedSize)
	}
	c.key = ed25519.NewKeyFromSeed(seed)

	c.sessionSecret = []byte(os.Getenv("SESSION_SECRET"))
	if len(c.sessionSecret) < 32 {
		return config{}, fmt.Errorf("config: SESSION_SECRET must be at least 32 bytes")
	}
	return c, nil
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
